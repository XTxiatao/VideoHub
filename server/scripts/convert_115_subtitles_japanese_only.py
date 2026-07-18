#!/usr/bin/env python3
"""Convert selected AList video subtitles to Japanese-only SRT assets.

The script reads rows from a FocusLock video library SQLite database, downloads
each row's subtitle source from AList WebDAV, filters the subtitle cues to
Japanese text, uploads the filtered SRT back to the artifact library, and
updates the row metadata in the database.
"""

from __future__ import annotations

import argparse
import base64
import contextlib
import datetime as dt
import html
import json
import os
import re
import shutil
import sqlite3
import subprocess
import sys
import tempfile
import urllib.error
import urllib.parse
import urllib.request
from dataclasses import dataclass
from pathlib import Path


DEFAULT_REPO_ROOT = Path(os.environ.get("FOCUSLOCK_REPO_ROOT", "/home/tao/FocusLock"))
DEFAULT_DB = DEFAULT_REPO_ROOT / "server/runtime/video_library.db"
DEFAULT_ALIST_BASE = os.environ.get("FOCUSLOCK_ALIST_BASE_URL", "http://127.0.0.1:5244")
DEFAULT_ALIST_ROOT = os.environ.get("FOCUSLOCK_ALIST_FOCUSLOCK_ROOT", "/115/FocusLock")
DEFAULT_DB_RELATIVE = os.environ.get("FOCUSLOCK_ALIST_VIDEO_DB_RELATIVE", "video/database/video_library.db")
ALIST_PASSWORD_FILE = Path(os.environ.get("FOCUSLOCK_ALIST_PASSWORD_FILE", "~/.config/alist/.admin_password")).expanduser()

SRT_TIME_RE = re.compile(
    r"^\s*(\d{1,2}:\d{2}:\d{2}[,.]\d{1,3})\s+-->\s+"
    r"(\d{1,2}:\d{2}:\d{2}[,.]\d{1,3})(.*)$"
)
HTML_TAG_RE = re.compile(r"<[^>]+>")
ASS_OVERRIDE_RE = re.compile(r"\{\\[^}]*\}")
ASS_AN_RE = re.compile(r"\{\\an\d+\}")
ZERO_WIDTH_RE = re.compile("[\u200b-\u200f\u202a-\u202e\u2066-\u2069\ufeff]")
ASS_NON_DIALOGUE_STYLE_RE = re.compile(
    r"(^|[-_ ])(?:op\d*|ed\d*|staff|title|next|tips|screen|stand|sign|logo|credit|"
    r"kara(?:oke)?|song|lyric|fx|effect)(?:[-_ ]|$)",
    re.IGNORECASE,
)
ASS_JAPANESE_STYLE_RE = re.compile(
    r"(?:^|[-_ ])(?:jp|ja|jpn|japanese|日文|日语|日本語)(?:[-_ ]|$)|textjp|textja",
    re.IGNORECASE,
)
ASS_CHINESE_STYLE_RE = re.compile(
    r"(?:^|[-_ ])(?:ch|chs|cht|cn|zh|zho|chi|sc|tc|中文|简体|繁体)(?:[-_ ]|$)|textch|textzh|textcn",
    re.IGNORECASE,
)


@dataclass(frozen=True)
class VideoRow:
    video_id: str
    title: str
    uploader: str
    source_language: str
    subtitle_url: str
    subtitle_candidates_json: str
    subtitles_json: str
    relative_path: str


@dataclass(frozen=True)
class SubtitleCandidate:
    relative: str
    format: str
    source_kind: str = "published"


@dataclass(frozen=True)
class ConversionResult:
    video_id: str
    subtitle_relative: str
    original_cues: int
    kept_cues: int
    output_bytes: int


class ScriptError(RuntimeError):
    pass


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="Convert selected FocusLock 115/AList subtitles to Japanese-only SRT files."
    )
    parser.add_argument("--db", default=str(DEFAULT_DB), help="SQLite video_library.db path.")
    parser.add_argument("--video-id", action="append", default=[], help="Video ID to process. Can be repeated.")
    parser.add_argument(
        "--where",
        default="",
        help="Additional SQL WHERE predicate appended with AND. Example: \"uploader LIKE '%%ジョジョ%%'\"",
    )
    parser.add_argument("--limit", type=int, default=0, help="Maximum rows to process. 0 means no limit.")
    parser.add_argument("--dry-run", action="store_true", help="Convert and report without uploading or DB writes.")
    parser.add_argument("--no-backup", action="store_true", help="Skip local database backup before writes.")
    parser.add_argument(
        "--include-missing-subtitles",
        action="store_true",
        help="Include rows whose DB subtitle fields are currently empty.",
    )
    parser.add_argument(
        "--prefer-source-sidecar",
        action="store_true",
        help="Try <uploader>/<title> sidecar subtitles before the published artifact subtitle.",
    )
    parser.add_argument(
        "--require-source-sidecar",
        action="store_true",
        help="Require an original sidecar subtitle and never fall back to a published artifact.",
    )
    parser.add_argument(
        "--source-sidecar-extension",
        action="append",
        default=[],
        help="Source sidecar extension to probe when --prefer-source-sidecar is set. Can be repeated.",
    )
    parser.add_argument(
        "--source-sidecar-prefix",
        default="",
        help="AList-relative directory prefix containing source series directories.",
    )
    parser.add_argument(
        "--continue-on-error",
        action="store_true",
        help="Continue processing later rows after a row fails.",
    )
    parser.add_argument(
        "--sync-db",
        action="store_true",
        help=f"Upload the updated DB to AList {DEFAULT_DB_RELATIVE} after successful writes.",
    )
    parser.add_argument("--alist-base-url", default=DEFAULT_ALIST_BASE, help="AList base URL.")
    parser.add_argument("--alist-root", default=DEFAULT_ALIST_ROOT, help="AList FocusLock root under /dav.")
    parser.add_argument("--alist-user", default=os.environ.get("FOCUSLOCK_ALIST_USERNAME", "admin"))
    parser.add_argument(
        "--alist-password",
        default=os.environ.get("FOCUSLOCK_ALIST_PASSWORD", ""),
        help="AList password. Defaults to ~/.config/alist/.admin_password when omitted.",
    )
    parser.add_argument(
        "--min-keep-ratio",
        type=float,
        default=0.05,
        help="Fail a row if fewer cues than this ratio are kept. Use 0 to disable.",
    )
    parser.add_argument(
        "--max-output-bytes",
        type=int,
        default=2 * 1024 * 1024,
        help="Fail before upload when the cleaned subtitle exceeds this size. Use 0 to disable.",
    )
    parser.add_argument(
        "--overwrite",
        action=argparse.BooleanOptionalAction,
        default=True,
        help="Overwrite the published subtitle path in AList.",
    )
    return parser.parse_args()


def main() -> int:
    args = parse_args()
    db_path = Path(args.db)
    if not db_path.exists():
        raise ScriptError(f"database not found: {db_path}")

    password = args.alist_password or read_text_if_exists(ALIST_PASSWORD_FILE).strip()
    if not password:
        raise ScriptError("AList password is empty; set --alist-password or FOCUSLOCK_ALIST_PASSWORD")
    auth_header = basic_auth(args.alist_user, password)

    rows = load_rows(db_path, args.video_id, args.where, args.limit, args.include_missing_subtitles)
    if not rows:
        print("No matching rows.")
        return 0

    if not args.dry_run and not args.no_backup:
        backup_path = backup_database(db_path)
        print(f"Database backup: {backup_path}")

    converted: list[ConversionResult] = []
    failures: list[tuple[str, str]] = []
    with tempfile.TemporaryDirectory(prefix="focuslock-ja-subtitle-") as tmp:
        tmp_dir = Path(tmp)
        for row in rows:
            try:
                result = process_row(row, tmp_dir, args, auth_header)
            except Exception as err:
                if not args.continue_on_error:
                    raise
                failures.append((row.video_id, str(err)))
                print(f"{row.video_id}: failed: {err}", file=sys.stderr)
                continue
            converted.append(result)
            print(
                f"{result.video_id}: cues {result.kept_cues}/{result.original_cues}, "
                f"bytes={result.output_bytes}, subtitle={result.subtitle_relative}"
            )

    if not args.dry_run and args.sync_db:
        upload_file_to_alist(db_path, DEFAULT_DB_RELATIVE, args, auth_header)
        print(f"Synced DB to AList: {DEFAULT_DB_RELATIVE}")

    print(f"Processed {len(converted)} row(s).")
    if failures:
        print(f"Failed {len(failures)} row(s):")
        for video_id, error in failures:
            print(f"  {video_id}: {error}")
        return 1
    return 0


def load_rows(
    db_path: Path,
    video_ids: list[str],
    where: str,
    limit: int,
    include_missing_subtitles: bool = False,
) -> list[VideoRow]:
    clauses = ["deleted_at = ''"]
    params: list[object] = []
    if not include_missing_subtitles:
        clauses.extend(["has_subtitle = 1", "subtitle_url != ''"])
    if video_ids:
        placeholders = ",".join("?" for _ in video_ids)
        clauses.append(f"video_id IN ({placeholders})")
        params.extend(video_ids)
    if where.strip():
        clauses.append(f"({where.strip()})")
    sql = f"""
        SELECT video_id, source_language, subtitle_url, subtitle_candidates_json,
               subtitles_json, relative_path, title, uploader
        FROM videos
        WHERE {' AND '.join(clauses)}
        ORDER BY updated_at DESC, video_id
    """
    if limit > 0:
        sql += " LIMIT ?"
        params.append(limit)
    with sqlite3.connect(str(db_path)) as db:
        db.row_factory = sqlite3.Row
        return [
            VideoRow(
                video_id=row["video_id"],
                title=row["title"],
                uploader=row["uploader"],
                source_language=row["source_language"],
                subtitle_url=row["subtitle_url"],
                subtitle_candidates_json=row["subtitle_candidates_json"],
                subtitles_json=row["subtitles_json"],
                relative_path=row["relative_path"],
            )
            for row in db.execute(sql, params)
        ]


def process_row(row: VideoRow, tmp_dir: Path, args: argparse.Namespace, auth_header: str) -> ConversionResult:
    candidate = subtitle_candidate_for_row(row, args)
    if candidate is None:
        raise ScriptError(f"{row.video_id}: no AList subtitle relative path found")

    source_path = tmp_dir / f"{safe_file_stem(row.video_id)}.source.{candidate.format}"
    srt_path = tmp_dir / f"{safe_file_stem(row.video_id)}.source.srt"
    output_path = tmp_dir / f"{safe_file_stem(row.video_id)}.ja.srt"

    downloaded_candidate = download_first_available_candidate(candidate, source_path, row, args, auth_header)
    if downloaded_candidate.format in {"ass", "ssa"}:
        original_cues, kept_cues = write_japanese_only_from_ass(source_path, output_path)
    elif downloaded_candidate.format == "srt":
        srt_path = source_path
        original_cues, kept_cues = write_japanese_only_srt(srt_path, output_path)
    else:
        convert_subtitle_to_srt(source_path, srt_path)
        original_cues, kept_cues = write_japanese_only_srt(srt_path, output_path)
    validate_japanese_only_srt(output_path, args.max_output_bytes)
    output_bytes = output_path.stat().st_size
    if kept_cues == 0:
        raise ScriptError(f"{row.video_id}: no Japanese cues kept from {candidate.relative}")
    if args.min_keep_ratio > 0 and original_cues > 0 and kept_cues / original_cues < args.min_keep_ratio:
        raise ScriptError(
            f"{row.video_id}: kept cue ratio too low: {kept_cues}/{original_cues} "
            f"< {args.min_keep_ratio:.3f}"
        )

    subtitle_relative = output_subtitle_relative(row, downloaded_candidate)
    if not args.dry_run:
        upload_file_to_alist(output_path, subtitle_relative, args, auth_header)
        update_database_row(Path(args.db), row, subtitle_relative)

    return ConversionResult(row.video_id, subtitle_relative, original_cues, kept_cues, output_bytes)


def subtitle_candidate_for_row(row: VideoRow, args: argparse.Namespace) -> SubtitleCandidate | None:
    if args.prefer_source_sidecar or args.require_source_sidecar:
        candidates = source_sidecar_candidates_for_row(row, args)
        if candidates:
            return candidates[0]

    values: list[str] = [row.subtitle_url]
    values.extend(decode_string_list(row.subtitle_candidates_json))
    for item in decode_json_list(row.subtitles_json):
        if isinstance(item, dict):
            values.append(str(item.get("url", "")))
            values.extend(str(value) for value in item.get("urlCandidates", []) if value)

    for value in values:
        relative = alist_relative_from_value(value)
        if relative and subtitle_extension(relative):
            return SubtitleCandidate(relative=relative, format=subtitle_extension(relative).lstrip("."), source_kind="published")

    if row.relative_path:
        base = row.relative_path.rsplit("/", 1)[0]
        return SubtitleCandidate(relative=f"{base}/{row.video_id}.srt", format="srt", source_kind="published")
    return None


def source_sidecar_candidates_for_row(row: VideoRow, args: argparse.Namespace) -> list[SubtitleCandidate]:
    uploader = clean_relative_component(row.uploader)
    title = clean_relative_component(row.title or Path(row.relative_path).stem)
    if not uploader or not title:
        return []
    prefix = clean_relative_component(getattr(args, "source_sidecar_prefix", ""))
    base = "/".join(part for part in (prefix, uploader) if part)
    extensions = args.source_sidecar_extension or ["ass", "ssa", "srt", "vtt"]
    candidates: list[SubtitleCandidate] = []
    for extension in extensions:
        suffix, fmt = normalize_source_sidecar_extension(extension)
        if not suffix:
            continue
        candidates.append(SubtitleCandidate(f"{base}/{title}{suffix}", fmt, source_kind="source_sidecar"))
    return candidates


def normalize_source_sidecar_extension(extension: str) -> tuple[str, str]:
    suffix = ("." + (extension or "").strip().lstrip(".")).lower()
    if suffix == ".":
        return "", ""
    fmt = suffix.rsplit(".", 1)[-1]
    if fmt not in {"ass", "ssa", "srt", "vtt"}:
        return "", ""
    return suffix, fmt


def download_first_available_candidate(
    candidate: SubtitleCandidate,
    output_path: Path,
    row: VideoRow,
    args: argparse.Namespace,
    auth_header: str,
) -> SubtitleCandidate:
    candidates = download_candidates_for_row(row, args)
    if candidate.source_kind != "source_sidecar":
        candidates = [candidate]

    errors: list[str] = []
    for item in candidates:
        try:
            download_alist_relative(item.relative, output_path, args, auth_header)
            return item
        except urllib.error.HTTPError as err:
            errors.append(f"{item.relative}: HTTP {err.code}")
        except Exception as err:
            errors.append(f"{item.relative}: {err}")
    raise ScriptError(f"{row.video_id}: subtitle download failed; " + "; ".join(errors))


def download_candidates_for_row(row: VideoRow, args: argparse.Namespace) -> list[SubtitleCandidate]:
    candidates = source_sidecar_candidates_for_row(row, args)
    if getattr(args, "require_source_sidecar", False):
        return candidates
    published = subtitle_candidate_for_row_without_source(row)
    if published is not None:
        candidates.append(published)
    return candidates


def subtitle_candidate_for_row_without_source(row: VideoRow) -> SubtitleCandidate | None:
    values: list[str] = [row.subtitle_url]
    values.extend(decode_string_list(row.subtitle_candidates_json))
    for item in decode_json_list(row.subtitles_json):
        if isinstance(item, dict):
            values.append(str(item.get("url", "")))
            values.extend(str(value) for value in item.get("urlCandidates", []) if value)
    for value in values:
        relative = alist_relative_from_value(value)
        if relative and subtitle_extension(relative):
            return SubtitleCandidate(relative=relative, format=subtitle_extension(relative).lstrip("."), source_kind="published")
    return None


def alist_relative_from_value(value: str) -> str:
    value = (value or "").strip()
    if not value:
        return ""
    if value.startswith("video/"):
        return value.lstrip("/")
    parsed = urllib.parse.urlparse(value)
    path = urllib.parse.unquote(parsed.path or "")
    marker = "/media/video/"
    if marker in path:
        return path.split(marker, 1)[1].lstrip("/")
    focuslock = "/FocusLock/"
    if focuslock in path:
        return path.split(focuslock, 1)[1].lstrip("/")
    return ""


def subtitle_extension(relative: str) -> str:
    suffix = Path(relative).suffix.lower()
    if suffix in {".srt", ".ass", ".ssa", ".vtt"}:
        return suffix
    return ""


def write_japanese_only_srt(source_path: Path, output_path: Path) -> tuple[int, int]:
    cues = parse_srt(source_path.read_text(encoding="utf-8-sig", errors="replace"))
    kept: list[tuple[str, list[str]]] = []
    for timing, lines in cues:
        japanese_lines = japanese_dialogue_lines(lines)
        if japanese_lines:
            kept.append((timing, japanese_lines))
    write_srt_cues(kept, output_path)
    return len(cues), len(kept)


def validate_japanese_only_srt(path: Path, max_bytes: int) -> int:
    size = path.stat().st_size
    if max_bytes > 0 and size > max_bytes:
        raise ScriptError(f"cleaned subtitle exceeds max bytes: {size} > {max_bytes}")
    cues = parse_srt(path.read_text(encoding="utf-8-sig", errors="replace"))
    if not cues:
        raise ScriptError("cleaned subtitle has no cues")
    for index, (_, lines) in enumerate(cues, start=1):
        for line in lines:
            if HTML_TAG_RE.search(line) or "{" in line or "}" in line:
                raise ScriptError(f"non-Japanese or non-dialogue cue at {index}: {line}")
            normalized = normalize_subtitle_text(line)
            if not normalized or not is_japanese_subtitle_text([normalized]):
                raise ScriptError(f"non-Japanese or non-dialogue cue at {index}: {line}")
    return len(cues)


def write_japanese_only_from_ass(source_path: Path, output_path: Path) -> tuple[int, int]:
    cues = parse_ass(source_path.read_text(encoding="utf-8-sig", errors="replace"))
    kept: list[tuple[str, list[str]]] = []
    for timing, text in cues:
        japanese_lines = japanese_dialogue_lines(text.splitlines())
        if japanese_lines:
            kept.append((timing, japanese_lines))
    kept = dedupe_srt_cues(kept)
    write_srt_cues(kept, output_path)
    return len(cues), len(kept)


def japanese_dialogue_lines(lines: list[str]) -> list[str]:
    result: list[str] = []
    for line in lines:
        normalized = normalize_subtitle_text(line)
        if not normalized:
            continue
        if is_japanese_subtitle_text([normalized]):
            result.append(normalized)
    return result


def write_srt_cues(cues: list[tuple[str, list[str]]], output_path: Path) -> None:
    lines: list[str] = []
    for index, (timing, text) in enumerate(cues, start=1):
        lines.append(str(index))
        lines.append(timing)
        lines.extend(text)
        lines.append("")
    output_path.write_text("\n".join(lines).rstrip() + "\n", encoding="utf-8")


def parse_srt(text: str) -> list[tuple[str, list[str]]]:
    text = text.replace("\r\n", "\n").replace("\r", "\n")
    blocks = re.split(r"\n{2,}", text.strip())
    cues: list[tuple[str, list[str]]] = []
    for block in blocks:
        lines = [line for line in block.split("\n") if line.strip()]
        if not lines:
            continue
        timing_index = -1
        for index, line in enumerate(lines[:3]):
            if SRT_TIME_RE.match(line):
                timing_index = index
                break
        if timing_index < 0:
            continue
        timing = lines[timing_index].replace(".", ",")
        cue_text = lines[timing_index + 1 :]
        if cue_text:
            cues.append((timing, cue_text))
    return cues


def parse_ass(text: str) -> list[tuple[str, str]]:
    events = False
    fields: list[str] = []
    cues: list[tuple[str, str]] = []
    for raw_line in text.replace("\r\n", "\n").replace("\r", "\n").split("\n"):
        line = raw_line.strip("\ufeff")
        section = line.strip().lower()
        if section.startswith("[") and section.endswith("]"):
            events = section == "[events]"
            continue
        if not events:
            continue
        if line.lower().startswith("format:"):
            fields = [part.strip().lower() for part in line.split(":", 1)[1].split(",")]
            continue
        if not line.lower().startswith("dialogue:"):
            continue
        cue = parse_ass_dialogue(line, fields)
        if cue is not None:
            cues.append(cue)
    return cues


def parse_ass_dialogue(line: str, fields: list[str]) -> tuple[str, str] | None:
    payload = line.split(":", 1)[1].lstrip()
    active_fields = fields or [
        "layer",
        "start",
        "end",
        "style",
        "name",
        "marginl",
        "marginr",
        "marginv",
        "effect",
        "text",
    ]
    parts = payload.split(",", len(active_fields) - 1)
    if len(parts) < len(active_fields):
        return None
    values = {field: parts[index].strip() for index, field in enumerate(active_fields)}
    start = values.get("start", "")
    end = values.get("end", "")
    style = values.get("style", "")
    effect = values.get("effect", "")
    raw_text = values.get("text", "")
    if not start or not end or not raw_text:
        return None
    if should_skip_ass_dialogue(style, effect, raw_text):
        return None
    text = normalize_ass_text(raw_text)
    if not text or looks_like_ass_vector_draw(text):
        return None
    return f"{ass_time_to_srt(start)} --> {ass_time_to_srt(end)}", text


def should_skip_ass_dialogue(style: str, effect: str, raw_text: str) -> bool:
    style_clean = normalize_style_name(style)
    effect_clean = effect.strip().lower()
    if effect_clean:
        return True
    if ASS_NON_DIALOGUE_STYLE_RE.search(style_clean):
        return True
    if ASS_CHINESE_STYLE_RE.search(style_clean) and not ASS_JAPANESE_STYLE_RE.search(style_clean):
        return True
    if re.search(r"\\p[1-9]", raw_text):
        return True
    if re.search(r"\\k[fo]?\d+|\\K\d+", raw_text):
        return True
    return False


def normalize_ass_text(value: str) -> str:
    value = value.replace(r"\N", "\n").replace(r"\n", "\n").replace(r"\h", " ")
    value = re.sub(r"\{[^}]*\}", "", value)
    value = html.unescape(value)
    value = HTML_TAG_RE.sub("", value)
    value = ZERO_WIDTH_RE.sub("", value)
    lines = [collapse_spaces(line) for line in value.splitlines()]
    return "\n".join(line for line in lines if line).strip()


def normalize_style_name(value: str) -> str:
    return value.replace("_", "-").replace(".", "-").strip().lower()


def ass_time_to_srt(value: str) -> str:
    value = value.strip().replace(".", ",")
    match = re.fullmatch(r"(\d+):(\d{2}):(\d{2}),(\d{1,3})", value)
    if not match:
        return value
    hour, minute, second, fraction = match.groups()
    millis = fraction.ljust(3, "0")[:3]
    return f"{int(hour):02d}:{minute}:{second},{millis}"


def dedupe_srt_cues(cues: list[tuple[str, list[str]]]) -> list[tuple[str, list[str]]]:
    seen: set[tuple[str, str]] = set()
    result: list[tuple[str, list[str]]] = []
    for timing, lines in cues:
        text = "\n".join(lines).strip()
        key = (timing, text)
        if key in seen:
            continue
        seen.add(key)
        result.append((timing, lines))
    return result


def is_japanese_subtitle_text(lines: list[str]) -> bool:
    text = normalize_subtitle_text("\n".join(lines))
    if not text:
        return False
    if looks_like_ass_vector_draw(text):
        return False
    kana = count_range(text, "\u3040", "\u30ff") + count_range(text, "\uff66", "\uff9f")
    cjk = count_range(text, "\u4e00", "\u9fff")
    hangul = count_range(text, "\uac00", "\ud7af")
    if hangul:
        return False
    if kana > 0:
        return True
    simplified_markers = sum(text.count(char) for char in "的了吗这们个为是下载试看学习字幕翻译校对压制后期")
    if cjk > 0 and simplified_markers == 0 and has_japanese_punctuation_or_particles(text):
        return True
    return False


def normalize_subtitle_text(value: str) -> str:
    value = html.unescape(value)
    value = HTML_TAG_RE.sub("", value)
    value = ASS_OVERRIDE_RE.sub("", value)
    value = ASS_AN_RE.sub("", value)
    value = ZERO_WIDTH_RE.sub("", value)
    return value.strip()


def looks_like_ass_vector_draw(text: str) -> bool:
    stripped = re.sub(r"[\s,.-]+", " ", text.lower()).strip()
    return bool(re.fullmatch(r"[mnlbspc0-9 ]+", stripped)) and any(token in stripped.split() for token in {"m", "l"})


def count_range(value: str, start: str, end: str) -> int:
    return sum(1 for char in value if start <= char <= end)


def has_japanese_punctuation_or_particles(text: str) -> bool:
    return any(marker in text for marker in ("。", "「", "」", "…", "だ", "です", "ます", "ない", "だった"))


def output_subtitle_relative(row: VideoRow, source: SubtitleCandidate) -> str:
    if row.subtitle_url:
        relative = alist_relative_from_value(row.subtitle_url)
        if relative:
            return with_extension(relative, ".srt")
    if source.source_kind == "published" and source.relative.startswith("video/"):
        return with_extension(source.relative, ".srt")
    if row.relative_path:
        return with_extension(row.relative_path, ".srt")
    return with_extension(source.relative, ".srt")


def clean_relative_component(value: str) -> str:
    value = (value or "").strip().strip("/")
    value = value.replace("\\", "/")
    parts = [part.strip() for part in value.split("/") if part.strip() and part.strip() not in {".", ".."}]
    return "/".join(parts)


def collapse_spaces(value: str) -> str:
    return re.sub(r"[ \t]+", " ", value).strip()


def download_alist_relative(relative: str, output_path: Path, args: argparse.Namespace, auth_header: str) -> None:
    request = urllib.request.Request(alist_webdav_url(relative, args), headers={"Authorization": auth_header})
    with urllib.request.urlopen(request, timeout=60) as response:
        output_path.write_bytes(response.read())


def upload_file_to_alist(local_path: Path, relative: str, args: argparse.Namespace, auth_header: str) -> None:
    headers = {
        "Authorization": auth_header,
        "Content-Type": "application/octet-stream",
        "Overwrite": "T" if args.overwrite else "F",
    }
    data = local_path.read_bytes()
    request = urllib.request.Request(alist_webdav_url(relative, args), data=data, headers=headers, method="PUT")
    try:
        with urllib.request.urlopen(request, timeout=120) as response:
            if response.status not in {200, 201, 204}:
                raise ScriptError(f"upload failed {relative}: HTTP {response.status}")
    except urllib.error.HTTPError as err:
        body = err.read().decode("utf-8", errors="replace")
        raise ScriptError(f"upload failed {relative}: HTTP {err.code} {body}") from err


def alist_webdav_url(relative: str, args: argparse.Namespace) -> str:
    base = args.alist_base_url.rstrip("/")
    root = "/" + args.alist_root.strip("/")
    path = "/dav" + root + "/" + relative.strip("/")
    return base + urllib.parse.quote(path, safe="/:@")


def update_database_row(db_path: Path, row: VideoRow, subtitle_relative: str) -> None:
    now = dt.datetime.now(dt.timezone.utc).astimezone().isoformat(timespec="seconds")
    subtitles = [{
        "language": "ja",
        "label": "日文",
        "url": subtitle_relative,
        "urlCandidates": [subtitle_relative],
        "format": "srt",
    }]
    with sqlite3.connect(str(db_path)) as db:
        db.execute(
            """
            UPDATE videos
            SET source_language = 'ja',
                subtitle_url = ?,
                subtitle_candidates_json = ?,
                subtitles_json = ?,
                subtitle_source_kind = ?,
                has_subtitle = 1,
                updated_at = ?,
                db_updated_at = ?
            WHERE video_id = ? AND deleted_at = ''
            """,
            (
                subtitle_relative,
                json.dumps([subtitle_relative], ensure_ascii=False, separators=(",", ":")),
                json.dumps(subtitles, ensure_ascii=False, separators=(",", ":")),
                "sidecar_japanese_only",
                now,
                now,
                row.video_id,
            ),
        )
        db.commit()


def convert_subtitle_to_srt(source_path: Path, target_path: Path) -> None:
    ffmpeg = shutil.which("ffmpeg")
    if not ffmpeg:
        ffmpeg = os.environ.get("FOCUSLOCK_FFMPEG", "")
    if not ffmpeg:
        raise ScriptError("ffmpeg not found for non-SRT subtitle conversion")
    result = subprocess.run(
        [ffmpeg, "-hide_banner", "-loglevel", "error", "-y", "-i", str(source_path), str(target_path)],
        text=True,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        check=False,
    )
    if result.returncode != 0:
        raise ScriptError(f"ffmpeg subtitle conversion failed: {result.stderr.strip()}")
    if not target_path.exists() or target_path.stat().st_size <= 0:
        raise ScriptError("ffmpeg subtitle conversion produced empty output")


def backup_database(db_path: Path) -> Path:
    stamp = dt.datetime.now().strftime("%Y%m%d_%H%M%S")
    backup_path = db_path.with_name(f"{db_path.name}.before_ja_subtitle_convert_{stamp}")
    shutil.copy2(db_path, backup_path)
    return backup_path


def with_extension(relative: str, extension: str) -> str:
    return str(Path(relative).with_suffix(extension)).replace(os.sep, "/")


def decode_string_list(value: str) -> list[str]:
    result = decode_json_list(value)
    return [str(item) for item in result if isinstance(item, str) and item.strip()]


def decode_json_list(value: str) -> list[object]:
    with contextlib.suppress(Exception):
        decoded = json.loads(value or "[]")
        if isinstance(decoded, list):
            return decoded
    return []


def safe_file_stem(value: str) -> str:
    return re.sub(r"[^A-Za-z0-9_.-]+", "_", value).strip("._") or "video"


def read_text_if_exists(path: Path) -> str:
    if path.exists():
        return path.read_text(encoding="utf-8", errors="replace")
    return ""


def basic_auth(username: str, password: str) -> str:
    token = base64.b64encode(f"{username}:{password}".encode("utf-8")).decode("ascii")
    return f"Basic {token}"


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except ScriptError as err:
        print(f"error: {err}", file=sys.stderr)
        raise SystemExit(1)
