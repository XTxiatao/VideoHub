import unittest
import sys
from pathlib import Path
from types import SimpleNamespace

sys.path.insert(0, str(Path(__file__).resolve().parent))

import generate_video_subtitle as subtitle


def segment(start, end, text, words=None):
    return SimpleNamespace(start=start, end=end, text=text, words=words or [])


def word(value, end):
    return SimpleNamespace(word=value, end=end)


class GenerateVideoSubtitleTest(unittest.TestCase):
    def test_uses_last_word_end_instead_of_long_segment_end(self):
        cues = subtitle.cues_from_segments([
            segment(10.0, 30.0, "hello world", [word("hello", 10.5), word("world", 11.2)]),
        ])

        self.assertEqual(len(cues), 1)
        self.assertAlmostEqual(cues[0].start, 10.0)
        self.assertAlmostEqual(cues[0].end, 11.45)

    def test_clamps_cue_before_next_start(self):
        cues = subtitle.cues_from_segments([
            segment(1.0, 10.0, "first", [word("first", 9.8)]),
            segment(3.0, 4.0, "second", [word("second", 3.5)]),
        ])

        self.assertEqual(len(cues), 2)
        self.assertAlmostEqual(cues[0].end, 2.88)

    def test_keeps_minimum_duration(self):
        cues = subtitle.cues_from_segments([
            segment(5.0, 5.2, "short", [word("short", 5.1)]),
        ])

        self.assertEqual(len(cues), 1)
        self.assertAlmostEqual(cues[0].end, 5.9)

    def test_timing_note_marks_word_timestamp_rule(self):
        self.assertEqual(subtitle.ASR_TIMING_NOTE, "NOTE FocusLock-ASR-Timing: word-v2")


if __name__ == "__main__":
    unittest.main()
