import importlib.util
import json
import sqlite3
import sys
import unittest
from pathlib import Path


SCRIPT = Path(__file__).resolve().parent / "scripts" / "convert_115_subtitles_japanese_only.py"
spec = importlib.util.spec_from_file_location("ja_subtitle_convert", SCRIPT)
module = importlib.util.module_from_spec(spec)
assert spec.loader is not None
sys.modules[spec.name] = module
spec.loader.exec_module(module)


class JapaneseSubtitleConvertTest(unittest.TestCase):
    def test_write_japanese_only_srt_filters_chinese_cues(self):
        with self.subTest("bilingual SRT"):
            tmp_path = Path(self._testMethodName)
            tmp_path.mkdir(exist_ok=True)
            self.addCleanup(lambda: remove_tree(tmp_path))
            source = tmp_path / "source.srt"
            output = tmp_path / "output.srt"
            source.write_text(
                """1
00:00:06,460 --> 00:00:07,320
<font face="思源黑体 CN Bold">下雨了</font>

2
00:00:06,460 --> 00:00:07,320
<font face="ＦＡ ゴシックＢ">雨だ…</font>

3
00:00:16,520 --> 00:00:16,890
<font>{\\an1}m -10 0 l 0 -20 l 10 0 l 0 20</font>
""",
                encoding="utf-8",
            )

            original, kept = module.write_japanese_only_srt(source, output)

            self.assertEqual(original, 3)
            self.assertEqual(kept, 1)
            text = output.read_text(encoding="utf-8")
            self.assertIn("雨だ", text)
            self.assertNotIn("下雨了", text)
            self.assertNotIn("m -10", text)

    def test_write_japanese_only_srt_keeps_only_japanese_lines_in_mixed_cue(self):
        tmp_path = Path(self._testMethodName)
        tmp_path.mkdir(exist_ok=True)
        self.addCleanup(lambda: remove_tree(tmp_path))
        source = tmp_path / "source.srt"
        output = tmp_path / "output.srt"
        source.write_text(
            """1
00:00:06,460 --> 00:00:07,320
下雨了
雨だ…

2
00:00:10,000 --> 00:00:12,000
字幕组招募中

3
00:00:13,000 --> 00:00:14,000
行くぞ ジョジョ
""",
            encoding="utf-8",
        )

        original, kept = module.write_japanese_only_srt(source, output)

        self.assertEqual(original, 3)
        self.assertEqual(kept, 2)
        text = output.read_text(encoding="utf-8")
        self.assertIn("雨だ", text)
        self.assertIn("行くぞ", text)
        self.assertNotIn("下雨了", text)
        self.assertNotIn("字幕组", text)

    def test_source_sidecar_candidates_accept_compound_language_extension(self):
        row = module.VideoRow(
            "archive115-ep01",
            "ジョジョの奇妙な冒険 黄金の風-ep01",
            "ジョジョの奇妙な冒険 黄金の風",
            "ja",
            "",
            "[]",
            "[]",
            "video/library/archive115/ジョジョの奇妙な冒険 黄金の風/ジョジョの奇妙な冒険 黄金の風-ep01.mp4",
        )
        args = argparse_namespace(source_sidecar_extension=["ja.ass", ".srt"])

        candidates = module.source_sidecar_candidates_for_row(row, args)

        self.assertEqual(candidates[0].relative, "ジョジョの奇妙な冒険 黄金の風/ジョジョの奇妙な冒険 黄金の風-ep01.ja.ass")
        self.assertEqual(candidates[0].format, "ass")
        self.assertEqual(candidates[1].relative, "ジョジョの奇妙な冒険 黄金の風/ジョジョの奇妙な冒険 黄金の風-ep01.srt")

    def test_download_candidates_require_source_sidecar_does_not_fallback_to_published(self):
        row = module.VideoRow(
            "archive115-ep26",
            "ジョジョの奇妙な冒険 黄金の風-ep26",
            "ジョジョの奇妙な冒険 黄金の風",
            "ja",
            "video/library/archive115/show/ep26.vtt",
            "[]",
            "[]",
            "video/library/archive115/show/ep26.mp4",
        )
        args = argparse_namespace(
            source_sidecar_extension=["ja.ass"],
            source_sidecar_prefix="preMedias/Japanese",
            require_source_sidecar=True,
        )

        candidates = module.download_candidates_for_row(row, args)

        self.assertEqual(
            candidates,
            [
                module.SubtitleCandidate(
                    "preMedias/Japanese/ジョジョの奇妙な冒険 黄金の風/ジョジョの奇妙な冒険 黄金の風-ep26.ja.ass",
                    "ass",
                    "source_sidecar",
                )
            ],
        )

    def test_validate_japanese_only_srt_rejects_chinese_and_markup_cues(self):
        tmp_path = Path(self._testMethodName)
        tmp_path.mkdir(exist_ok=True)
        self.addCleanup(lambda: remove_tree(tmp_path))
        subtitle = tmp_path / "bad.srt"
        subtitle.write_text(
            """1
00:00:01,000 --> 00:00:02,000
行くぞ ジョジョ

2
00:00:03,000 --> 00:00:04,000
字幕组招募中

3
00:00:05,000 --> 00:00:06,000
{\\p1}m 0 0 l 1 0 l 1 1
""",
            encoding="utf-8",
        )

        with self.assertRaisesRegex(module.ScriptError, "non-Japanese or non-dialogue cue"):
            module.validate_japanese_only_srt(subtitle, max_bytes=2 * 1024 * 1024)

    def test_write_japanese_only_from_ass_filters_effect_and_chinese_styles(self):
        tmp_path = Path(self._testMethodName)
        tmp_path.mkdir(exist_ok=True)
        self.addCleanup(lambda: remove_tree(tmp_path))
        source = tmp_path / "source.ass"
        output = tmp_path / "output.srt"
        source.write_text(
            """[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:01.00,0:00:02.00,JOJO5_textch,,0,0,0,,{\\pos(100,100)}下雨了
Dialogue: 0,0:00:01.00,0:00:02.00,JOJO5_textjp,,0,0,0,,{\\pos(100,130)}雨だ…
Dialogue: 0,0:00:03.00,0:00:04.00,JOJO5-op1-jp-2,,0,0,0,fx,{\\p1}m 0 0 l 1 0 l 1 1 l 0 1
Dialogue: 0,0:00:05.00,0:00:06.00,JOJO5-op1-jp,,0,0,0,,Don't care
""",
            encoding="utf-8",
        )

        original, kept = module.write_japanese_only_from_ass(source, output)

        self.assertEqual(original, 1)
        self.assertEqual(kept, 1)
        text = output.read_text(encoding="utf-8")
        self.assertIn("雨だ", text)
        self.assertNotIn("下雨了", text)
        self.assertNotIn("Don't care", text)
        self.assertNotIn("m 0 0", text)

    def test_update_database_row_writes_japanese_only_metadata(self):
        tmp_path = Path(self._testMethodName)
        tmp_path.mkdir(exist_ok=True)
        self.addCleanup(lambda: remove_tree(tmp_path))
        db_path = tmp_path / "video_library.db"
        with sqlite3.connect(db_path) as db:
            db.execute(
                """
                CREATE TABLE videos (
                    video_id TEXT PRIMARY KEY,
                    source_language TEXT NOT NULL DEFAULT '',
                    subtitle_url TEXT NOT NULL DEFAULT '',
                    subtitle_candidates_json TEXT NOT NULL DEFAULT '[]',
                    subtitles_json TEXT NOT NULL DEFAULT '[]',
                    subtitle_source_kind TEXT NOT NULL DEFAULT '',
                    has_subtitle INTEGER NOT NULL DEFAULT 0,
                    updated_at TEXT NOT NULL DEFAULT '',
                    db_updated_at TEXT NOT NULL DEFAULT '',
                    deleted_at TEXT NOT NULL DEFAULT ''
                )
                """
            )
            db.execute("INSERT INTO videos(video_id, deleted_at) VALUES('ep01', '')")

        row = module.VideoRow("ep01", "", "", "ja", "", "[]", "[]", "")
        module.update_database_row(db_path, row, "video/library/archive115/show/ep01/ep01.srt")

        with sqlite3.connect(db_path) as db:
            result = db.execute(
                """
                SELECT source_language, subtitle_url, subtitle_candidates_json,
                       subtitles_json, subtitle_source_kind, has_subtitle
                FROM videos WHERE video_id='ep01'
                """
            ).fetchone()

        self.assertEqual(result[0], "ja")
        self.assertEqual(result[1], "video/library/archive115/show/ep01/ep01.srt")
        self.assertEqual(json.loads(result[2]), ["video/library/archive115/show/ep01/ep01.srt"])
        self.assertEqual(json.loads(result[3])[0]["language"], "ja")
        self.assertEqual(result[4], "sidecar_japanese_only")
        self.assertEqual(result[5], 1)


def remove_tree(path: Path) -> None:
    for child in sorted(path.rglob("*"), reverse=True):
        if child.is_file():
            child.unlink()
        else:
            child.rmdir()
    if path.exists():
        path.rmdir()


def argparse_namespace(**kwargs):
    class Args:
        pass

    args = Args()
    for key, value in kwargs.items():
        setattr(args, key, value)
    return args


if __name__ == "__main__":
    unittest.main()
