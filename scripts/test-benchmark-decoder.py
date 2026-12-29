#!/usr/bin/env python3
import importlib.util
import json
import os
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

    def test_parse_fano_cycle_limit(self):
        self.assertEqual(MODULE.parse_fano_cycle_limit("10000"), 10000)
        self.assertEqual(MODULE.parse_fano_cycle_limit("2000"), 2000)
        with self.assertRaises(Exception):
            MODULE.parse_fano_cycle_limit("0")
        maximum = ((2 ** 32 - 1) - 2) // 81
        with self.assertRaises(Exception):
            MODULE.parse_fano_cycle_limit(str(maximum + 1))
        with self.assertRaises(Exception):
            MODULE.parse_fano_cycle_limit("not-a-number")

    def test_parse_candidate_limits(self):
        self.assertEqual(MODULE.parse_candidate_limits("8, 16,24"), [8, 16, 24])
        with self.assertRaises(Exception):
            MODULE.parse_candidate_limits("8,0,24")
        with self.assertRaises(Exception):
            MODULE.parse_candidate_limits("8,16,16")
        with self.assertRaises(Exception):
            MODULE.parse_candidate_limits("201")

    def test_match_type1_type2_type3_and_frequency(self):
        candidates = [
            {"index": 1, "center_hz": 1382.0, "quality_score": 0.9, "message": {"type": 1, "callsign": "KI7RM", "locator": "CN85", "power_dbm": 37}},
            {"index": 2, "center_hz": 1401.0, "quality_score": 0.8, "message": {"type": 2, "callsign": "PJ4/K1ABC", "power_dbm": 37}},
            {"index": 3, "center_hz": 1450.0, "quality_score": 0.7, "message": {"type": 3, "locator": "FK52UD", "power_dbm": 37, "call_hash_15": MODULE.wspr_callsign_hash15("W9XYZ")}},
        ]
        references = [
            {"type": 1, "callsign": "KI7RM", "locator": "CN85", "power_dbm": 37, "frequency_hz": 1382.1},
            {"type": 2, "callsign": "PJ4/K1ABC", "locator": "", "power_dbm": 37, "frequency_hz": 1401.0},
            {"type": 3, "callsign": "W9XYZ", "locator": "FK52UD", "power_dbm": 37, "frequency_hz": 1450.0},
        ]
        matches, missed, unmatched = MODULE.compare_records(references, candidates, 1.0)
        self.assertEqual(len(matches), 3)
        self.assertEqual(missed, [])
        self.assertEqual(unmatched, [])
        self.assertEqual(matches[0]["candidate"]["quality_score"], 0.9)

    def test_type3_callsign_hash_matches_reference_vectors(self):
        vectors = {
            "K9AN": 27513,
            "K1ABC": 6521,
            "PD2K": 13664,
            "W1AW": 5970,
            "PJ4/K1ABC": 19735,
            "K1ABC/P": 12544,
            "K1ABC/12": 5418,
            "K1ABC/QRP": 20647,
            "DL1ABC": 23390,
            "G4XYZ": 27086,
            "ABCDEFGHIJKL": 9624,
        }
        for callsign, expected in vectors.items():
            with self.subTest(callsign=callsign):
                self.assertEqual(MODULE.wspr_callsign_hash15(callsign), expected)

    def test_type3_hash_accepts_resolved_angle_bracket_callsigns(self):
        vectors = {
            "<K4AMQ>": 2299,
            "<NJ0U/4>": 25989,
            "<KJ4HTY>": 105,
            "<KM4TLA>": 24639,
        }
        for callsign, expected in vectors.items():
            with self.subTest(callsign=callsign):
                self.assertEqual(MODULE.wspr_callsign_hash15(callsign), expected)

        candidate = {
            "index": 1,
            "center_hz": 1590.0,
            "message": {
                "type": 3, "locator": "EM66QF", "power_dbm": 37,
                "call_hash_15": 2299,
            },
        }
        reference = {
            "type": 3, "callsign": "<K4AMQ>", "locator": "EM66QF",
            "power_dbm": 37, "frequency_hz": 1590.0,
        }
        self.assertTrue(MODULE.matches_reference(candidate, reference, 1.0))

    def test_type3_unknown_callsign_hash_is_not_confirmed(self):
        candidate = {
            "index": 1,
            "center_hz": 1450.0,
            "message": {"type": 3, "locator": "FK52UD", "power_dbm": 37, "call_hash_15": 1234},
        }
        reference = {
            "type": 3,
            "callsign": "<...>",
            "locator": "FK52UD",
            "power_dbm": 37,
            "frequency_hz": 1450.0,
        }
        self.assertFalse(MODULE.matches_reference(candidate, reference, 1.0))

    def test_type3_wrong_callsign_hash_is_not_confirmed(self):
        candidate = {
            "index": 1,
            "center_hz": 1450.0,
            "message": {
                "type": 3, "locator": "FK52UD", "power_dbm": 37,
                "call_hash_15": MODULE.wspr_callsign_hash15("K1ABC"),
            },
        }
        reference = {
            "type": 3, "callsign": "W9XYZ", "locator": "FK52UD",
            "power_dbm": 37, "frequency_hz": 1450.0,
        }
        self.assertFalse(MODULE.matches_reference(candidate, reference, 1.0))

    def test_frequency_mismatch_is_not_confirmed(self):
        candidate = {"index": 1, "center_hz": 1500.0, "message": {"type": 1, "callsign": "K1ABC", "locator": "FN42", "power_dbm": 37}}
        reference = {"type": 1, "callsign": "K1ABC", "locator": "FN42", "power_dbm": 37, "frequency_hz": 1510.0}
        self.assertFalse(MODULE.matches_reference(candidate, reference, 5.0))

    def test_summary_includes_runtime_and_candidate_measurement_aggregates(self):
        result = {
            "reference_count": 4,
            "unverifiable_reference_count": 1,
            "candidate_count": 3,
            "refined_candidates": 3,
            "glenda_valid_payloads": 1,
            "matched": 1,
            "reference_missed": 3,
            "glenda_unmatched": 0,
            "elapsed_seconds": 1.25,
            "decoder_config": {
                "max_candidates": 200,
                "max_fine_candidates": 200,
                "max_passes": 3,
                "fano_max_cycles_per_bit": 10000,
                "wideband": True,
                "more_candidates": False,
                "block_sizes": [1, 2, 3],
                "jitter_offsets": [0, -8, 8, -16, 16],
                "symbol_factor": 50.0,
                "bit_metric": False,
            },
            "passes": [{
                "pass": 0,
                "coarse_max_drift_hz": 4,
                "fine_drift_range_hz": 0.5,
                "min_sync_threshold": 0.12,
                "candidates_acquired": 3,
                "fine_grid_searches": 2,
                "fine_sync_attempts": 2,
                "fine_synchronized": 2,
                "decode_attempts": 2,
                "block_decode_trials": 5,
                "fano_decoded": 2,
                "fec_decoded": 1,
                "decoded": 1,
                "subtracted": 1,
            }],
            "candidate_measurements": [
                {
                    "quality_score": 0.75,
                    "block_trials": [
                        {"jitter_samples": 0, "block_size": 1, "bit_metric": False},
                        {"jitter_samples": -8, "block_size": 1, "bit_metric": False},
                    ],
                },
                {
                    "quality_score": 0.25,
                    "block_trials": [
                        {"jitter_samples": 0, "block_size": 1, "bit_metric": True},
                    ],
                },
            ],
        }
        run = MODULE.summarize_run(8, [result], [])
        self.assertEqual(run["totals"]["verifiable_reference_messages"], 3)
        self.assertEqual(run["totals"]["unverifiable_reference_messages"], 1)
        self.assertAlmostEqual(run["reference_coverage_percent"], 25.0)
        self.assertAlmostEqual(run["verifiable_reference_coverage_percent"], 100.0 / 3.0)
        self.assertEqual(run["totals"]["candidate_count"], 3)
        self.assertAlmostEqual(run["totals"]["elapsed_seconds"], 1.25)
        self.assertAlmostEqual(run["totals"]["mean_candidate_quality_score"], 0.5)
        self.assertEqual(run["totals"]["classification_counts"]["reference_matched"], 0)
        self.assertEqual(run["totals"]["classification_counts"]["extra_independently_confirmed"], 0)
        self.assertEqual(run["totals"]["classification_counts"]["verified_false"], 0)
        self.assertEqual(run["totals"]["block_trial_count"], 3)
        self.assertEqual(run["totals"]["jitter_trial_counts"], {"-8": 1, "0": 2})
        self.assertEqual(run["totals"]["block_size_trial_counts"], {"1": 3})
        self.assertEqual(run["totals"]["bit_metric_trial_count"], 1)
        self.assertEqual(run["totals"]["pass_totals"][0]["pass"], 1)
        self.assertEqual(run["totals"]["pass_totals"][0]["coarse_max_drift_hz"], 4)
        self.assertEqual(run["totals"]["pass_totals"][0]["fine_drift_range_hz"], 0.5)
        self.assertEqual(run["totals"]["pass_totals"][0]["min_sync_threshold"], 0.12)
        self.assertEqual(run["totals"]["pass_totals"][0]["block_decode_trials"], 5)
        self.assertEqual(run["totals"]["pass_totals"][0]["fano_decoded"], 2)
        self.assertEqual(run["totals"]["pass_totals"][0]["fec_decoded"], 1)
        self.assertEqual(run["totals"]["decoder_configurations"][0]["max_fine_candidates"], 200)
        self.assertEqual(run["totals"]["decoder_configurations"][0]["fano_max_cycles_per_bit"], 10000)
        self.assertEqual(run["totals"]["decoder_configurations"][0]["jitter_offsets"], [0, -8, 8, -16, 16])


    def test_run_one_retains_measurements_for_matched_and_rejected_candidates(self):
        fake_report = {
            "refined_candidates": 2,
            "candidates": [
                {
                    "index": 1,
                    "center_hz": 1500.2,
                    "quality_score": 0.9,
                    "fano_path_metric": 1234,
                    "fano_metric_per_input_bit": 15.23,
                    "fec_status": "unconfirmed",
                    "message": {"type": 1, "callsign": "PD2K", "locator": "JO21", "power_dbm": 10},
                },
                {
                    "index": 2,
                    "center_hz": 1510.0,
                    "quality_score": 0.2,
                    "fano_path_metric": None,
                    "fano_metric_per_input_bit": None,
                    "fec_status": "rejected",
                    "fec_error": "Fano decoder timed out",
                },
            ],
        }
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            fake_binary = root / "fake-glenda"
            fake_binary.write_text(
                "#!/usr/bin/env python3\nimport json\nprint(json.dumps(" + repr(fake_report) + "))\n"
            )
            fake_binary.chmod(0o755)
            wav_path = root / "sample.wav"
            wav_path.write_bytes(b"not read by the fake binary")
            reference = [{
                "type": 1,
                "callsign": "PD2K",
                "locator": "JO21",
                "power_dbm": 10,
                "frequency_hz": 1500.0,
            }]
            result = MODULE.run_one(fake_binary, wav_path, reference, 5.0, 8)

        self.assertEqual(result["candidate_count"], 2)
        measurements = {item["index"]: item for item in result["candidate_measurements"]}
        self.assertEqual(measurements[1]["reference_status"], "matched")
        self.assertEqual(measurements[1]["classification"], "reference_matched")
        self.assertEqual(measurements[1]["fano_path_metric"], 1234)
        self.assertEqual(measurements[2]["reference_status"], "not_decoded")
        self.assertEqual(measurements[2]["classification"], "not_decoded")
        self.assertEqual(result["matches"][0]["candidate"]["quality_score"], 0.9)

    def test_run_one_classifies_unverified_unique_and_suppressed_duplicates(self):
        fake_report = {
            "candidate_count": 3,
            "refined_candidates": 2,
            "candidates": [
                {
                    "index": 1,
                    "center_hz": 1500.0,
                    "fec_status": "unconfirmed",
                    "message": {"type": 1, "callsign": "K1ABC", "locator": "FN42", "power_dbm": 37},
                },
                {
                    "index": 2,
                    "center_hz": 1500.1,
                    "fec_status": "rejected",
                    "attempt_status": "duplicate-hypothesis",
                    "message": {"type": 1, "callsign": "K1ABC", "locator": "FN42", "power_dbm": 37},
                },
                {
                    "index": 3,
                    "center_hz": 1510.0,
                    "fec_status": "rejected",
                    "fec_error": "Fano decoder timed out",
                },
            ],
        }
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            fake_binary = root / "fake-glenda"
            fake_binary.write_text(
                "#!/usr/bin/env python3\nimport json\nprint(json.dumps(" + repr(fake_report) + "))\n"
            )
            fake_binary.chmod(0o755)
            wav_path = root / "sample.wav"
            wav_path.write_bytes(b"not read by the fake binary")
            result = MODULE.run_one(fake_binary, wav_path, [], 5.0, 8)

        measurements = {item["index"]: item for item in result["candidate_measurements"]}
        self.assertEqual(measurements[1]["classification"], "extra_unique_unverified")
        self.assertEqual(measurements[2]["classification"], "duplicate_suppressed")
        self.assertEqual(measurements[3]["classification"], "not_decoded")
        totals = MODULE.summarize_run(8, [result], [])["totals"]
        self.assertEqual(totals["classification_counts"]["extra_unique_unverified"], 1)
        self.assertEqual(totals["classification_counts"]["duplicate_suppressed"], 1)
        self.assertEqual(totals["classification_counts"]["verified_false"], 0)
        self.assertEqual(totals["attempt_status_counts"]["duplicate-hypothesis"], 1)

    def test_run_one_wsprd_uses_fine_candidate_limit_and_aggregate_count(self):
        fake_report = {
            "candidate_count": 7,
            "refined_candidates": 3,
            "fano_max_cycles_per_bit": 2000,
            "candidates": [
                {
                    "index": 1,
                    "center_hz": 1499.8,
                    "quality_score": 0.9,
                    "fano_path_metric": 1200,
                    "fec_status": "unconfirmed",
                    "message": {"type": 1, "callsign": "PD2K", "locator": "JO21", "power_dbm": 10},
                },
                {
                    "index": 2,
                    "center_hz": 1510.0,
                    "quality_score": 0.1,
                    "fec_status": "rejected",
                    "fec_error": "Fano timeout",
                },
                {
                    "index": 3,
                    "center_hz": 1520.0,
                    "quality_score": 0.6,
                    "fec_status": "unconfirmed",
                    "message": {"type": 1, "callsign": "W9XYZ", "locator": "EM10", "power_dbm": 23},
                },
            ],
        }
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            fake_binary = root / "fake-glenda"
            args_path = root / "args.json"
            fake_binary.write_text(
                "#!/usr/bin/env python3\nimport json,sys\nprint(json.dumps(" + repr(fake_report) + "))\n"
                + "open(" + repr(str(args_path)) + ", 'w').write(json.dumps(sys.argv))\n"
            )
            fake_binary.chmod(0o755)
            wav_path = root / "sample.wav"
            wav_path.write_bytes(b"not read by the fake binary")
            reference = [{
                "type": 1,
                "callsign": "PD2K",
                "locator": "JO21",
                "power_dbm": 10,
                "frequency_hz": 1499.8,
            }]
            independent_reference = [{
                "type": 1,
                "callsign": "W9XYZ",
                "locator": "EM10",
                "power_dbm": 23,
                "frequency_hz": 1520.0,
            }]
            result = MODULE.run_one(
                fake_binary, wav_path, reference, 5.0, 24, "wsprd",
                independent_reference, 2000,
            )
            command_args = json.loads(args_path.read_text())

        self.assertIn("-wsprd-fano-max-cycles-per-bit", command_args)
        self.assertIn("2000", command_args)
        self.assertEqual(result["decoder_config"]["fano_max_cycles_per_bit"], 2000)
        self.assertEqual(result["decoder"], "wsprd")
        self.assertEqual(result["candidate_count"], 7)
        self.assertEqual(result["refined_candidates"], 3)
        self.assertEqual(result["glenda_valid_payloads"], 2)
        self.assertEqual(result["matched"], 1)
        self.assertEqual(result["independently_confirmed"], 1)
        measurements = {item["index"]: item for item in result["candidate_measurements"]}
        self.assertEqual(measurements[1]["reference_status"], "matched")
        self.assertEqual(measurements[2]["reference_status"], "not_decoded")
        self.assertEqual(measurements[3]["classification"], "extra_independently_confirmed")

if __name__ == "__main__":
    unittest.main()
