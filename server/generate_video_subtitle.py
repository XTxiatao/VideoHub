#!/usr/bin/env python3
import argparse
from dataclasses import dataclass
import html
import sys
from typing import Iterable, Optional

from faster_whisper import WhisperModel

MIN_CUE_DURATION_SECONDS = 0.9
WORD_START_LEAD_SECONDS = 0.05
WORD_END_PADDING_SECONDS = 0.25
NEXT_CUE_GAP_SECONDS = 0.12
ASR_TIMING_NOTE = "NOTE FocusLock-ASR-Timing: word-v2"


@dataclass
class SubtitleCue:
    start: float
    end: float
    text: str


def format_timestamp(seconds: float) -> str:
    total_ms = max(0, int(round(seconds * 1000)))
    hours = total_ms // 3_600_000
    total_ms %= 3_600_000
    minutes = total_ms // 60_000
    total_ms %= 60_000
    secs = total_ms // 1000
    millis = total_ms % 1000
    return f"{hours:02d}:{minutes:02d}:{secs:02d}.{millis:03d}"


def normalize_language(language: str) -> Optional[str]:
    value = (language or "").strip().lower()
    if value in {"", "und", "auto"}:
        return None
    if value.startswith("zh"):
        return "zh"
    if value.startswith("ja"):
        return "ja"
    if value.startswith("en"):
        return "en"
    return value


def segment_text(segment) -> str:
    return " ".join((getattr(segment, "text", "") or "").strip().split())


def segment_word_end(segment) -> Optional[float]:
    words = getattr(segment, "words", None) or []
    for word in reversed(words):
        value = (getattr(word, "word", "") or "").strip()
        end = getattr(word, "end", None)
        if value and isinstance(end, (int, float)):
            return float(end)
    return None


def segment_word_start(segment) -> Optional[float]:
    words = getattr(segment, "words", None) or []
    for word in words:
        value = (getattr(word, "word", "") or "").strip()
        start = getattr(word, "start", None)
        if value and isinstance(start, (int, float)):
            return float(start)
    return None


def cue_from_segment(segment) -> Optional[SubtitleCue]:
    text = segment_text(segment)
    if not text:
        return None
    segment_start = float(getattr(segment, "start", 0.0) or 0.0)
    start = segment_start
    word_start = segment_word_start(segment)
    if word_start is not None and word_start > segment_start:
        start = max(0.0, word_start - WORD_START_LEAD_SECONDS)
    segment_end = float(getattr(segment, "end", start) or start)
    word_end = segment_word_end(segment)
    if word_end is not None and word_end > start:
        end = min(segment_end, word_end + WORD_END_PADDING_SECONDS)
    else:
        end = segment_end
    end = max(end, start + MIN_CUE_DURATION_SECONDS)
    return SubtitleCue(start=start, end=end, text=text)


def normalize_cue_timing(cues: list[SubtitleCue]) -> list[SubtitleCue]:
    normalized: list[SubtitleCue] = []
    for index, cue in enumerate(cues):
        start = max(0.0, cue.start)
        end = max(cue.end, start + MIN_CUE_DURATION_SECONDS)
        if index + 1 < len(cues):
            next_start = max(0.0, cues[index + 1].start)
            if next_start > start:
                end = min(end, max(start + MIN_CUE_DURATION_SECONDS, next_start - NEXT_CUE_GAP_SECONDS))
        normalized.append(SubtitleCue(start=start, end=end, text=cue.text))
    return normalized


def cues_from_segments(segments: Iterable) -> list[SubtitleCue]:
    cues = []
    for segment in segments:
        cue = cue_from_segment(segment)
        if cue is not None:
            cues.append(cue)
    return normalize_cue_timing(cues)


def main() -> int:
    parser = argparse.ArgumentParser(description="Generate a WebVTT subtitle file from a video/audio file.")
    parser.add_argument("--input", required=True, help="Input video or audio file.")
    parser.add_argument("--output", required=True, help="Output .vtt path.")
    parser.add_argument("--model", default="large-v3-turbo", help="faster-whisper model name or local path.")
    parser.add_argument("--language", default="", help="Preferred language hint: zh/en/ja/auto.")
    parser.add_argument("--compute-type", default="int8", help="faster-whisper compute type.")
    parser.add_argument("--cpu-threads", type=int, default=0, help="CPU threads for faster-whisper.")
    args = parser.parse_args()

    language = normalize_language(args.language)
    model = WhisperModel(
        args.model,
        device="auto",
        compute_type=args.compute_type,
        cpu_threads=args.cpu_threads,
    )
    segments, info = model.transcribe(
        args.input,
        language=language,
        vad_filter=True,
        beam_size=5,
        condition_on_previous_text=True,
        word_timestamps=True,
    )
    cues = cues_from_segments(segments)
    with open(args.output, "w", encoding="utf-8") as out:
        out.write(f"WEBVTT\n\n{ASR_TIMING_NOTE}\n\n")
        for cue in cues:
            out.write(f"{format_timestamp(cue.start)} --> {format_timestamp(cue.end)}\n")
            out.write(html.escape(cue.text, quote=False))
            out.write("\n\n")
    detected = getattr(info, "language", "") or "und"
    duration = getattr(info, "duration", 0.0) or 0.0
    print(f"language={detected} duration={duration:.2f}s segments={len(cues)}", file=sys.stderr)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
