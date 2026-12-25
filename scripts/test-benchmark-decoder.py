#!/usr/bin/env python3
import importlib.util
import tempfile
import unittest
from pathlib import Path

SCRIPT = Path(__file__).with_name("benchmark-decoder.py")
SPEC = importlib.util.spec_from_file_location("benchmark_decoder", SCRIPT)
MODULE = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(MODULE)


class BenchmarkParserTests(unittest.TestCase):
    def test_parse_type1_type2_type3_reference_rows(self):
        content = "\n".join([
            "1642 -11 0.7 14.096982 0 KI7RM CN85 37",
            "1642 -13 -0.1 14.097001 0 PJ4/K1ABC 37",
            "1642 -20 0.4 14.097050 -1 <...> FK52UD 37",
            "<DecodeFinished>",
        ])
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "reference.txt"
            path.write_text(content)
            records = MODULE.parse_reference_file(path, 14.0956)
        self.assertEqual([row["type"] for row in records], [1, 2, 3])
        self.assertEqual(records[0]["callsign"], "KI7RM")
        self.assertEqual(records[1]["locator"], "")
        self.assertEqual(records[2]["locator"], "FK52UD")

    def test_match_type1_type2_type3_and_frequency(self):
        candidates = [
            {"index": 1, "center_hz": 1382.0, "message": {"type": 1, "callsign": "KI7RM", "locator": "CN85", "power_dbm": 37}},
            {"index": 2, "center_hz": 1401.0, "message": {"type": 2, "callsign": "PJ4/K1ABC", "power_dbm": 37}},
            {"index": 3, "center_hz": 1450.0, "message": {"type": 3, "locator": "FK52UD", "power_dbm": 37}},
        ]
        references = [
            {"type": 1, "callsign": "KI7RM", "locator": "CN85", "power_dbm": 37, "frequency_hz": 1382.1},
            {"type": 2, "callsign": "PJ4/K1ABC", "locator": "", "power_dbm": 37, "frequency_hz": 1401.0},
            {"type": 3, "callsign": "<...>", "locator": "FK52UD", "power_dbm": 37, "frequency_hz": 1450.0},
        ]
        matches, missed, unmatched = MODULE.compare_records(references, candidates, 1.0)
        self.assertEqual(len(matches), 3)
        self.assertEqual(missed, [])
        self.assertEqual(unmatched, [])

    def test_frequency_mismatch_is_not_confirmed(self):
        candidate = {"index": 1, "center_hz": 1500.0, "message": {"type": 1, "callsign": "K1ABC", "locator": "FN42", "power_dbm": 37}}
        reference = {"type": 1, "callsign": "K1ABC", "locator": "FN42", "power_dbm": 37, "frequency_hz": 1510.0}
        self.assertFalse(MODULE.matches_reference(candidate, reference, 5.0))


if __name__ == "__main__":
    unittest.main()
