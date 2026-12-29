#!/usr/bin/env python3
"""Compare Glenda-WSPR decoders with WSJT-X reference logs at several limits.

The script uses only the Python standard library. It does not invoke WSJT-X;
the reference text files must already have been generated with wsprd. Candidate
limits mean legacy acquisition limits or native-wsprd fine-sync limits.
"""

import argparse
import json
import math
import os
import re
import subprocess
import sys
import time
from pathlib import Path


TIME_RE = re.compile(r"^\d{4}$")
DEFAULT_CANDIDATE_LIMITS = (8, 16, 24)


def parse_reference_file(path, dial_frequency_mhz):
    records = []
    for line_number, raw in enumerate(path.read_text(errors="replace").splitlines(), 1):
        fields = raw.split()
        if len(fields) < 7 or not TIME_RE.match(fields[0]):
            continue
        try:
            frequency_mhz = float(fields[3])
            power_dbm = int(fields[-1])
            drift = int(fields[4])
            dt_seconds = float(fields[2])
            snr_db = int(fields[1])
        except (ValueError, IndexError):
            continue

        if len(fields) >= 8:
            callsign, locator = fields[-3], fields[-2]
        else:
            callsign, locator = fields[-2], ""

        message_type = 3 if len(locator) == 6 or callsign.startswith("<") else (2 if not locator else 1)
        records.append({
            "time": fields[0],
            "snr_db": snr_db,
            "dt_seconds": dt_seconds,
            "frequency_mhz": frequency_mhz,
            "frequency_hz": (frequency_mhz - dial_frequency_mhz) * 1_000_000.0,
            "drift": drift,
            "callsign": callsign,
            "locator": locator,
            "power_dbm": power_dbm,
            "type": message_type,
            "source_line": line_number,
        })
    return records


def read_glenda_messages(report):
    messages = []
    for candidate in report.get("candidates", []):
        message = candidate.get("message")
        if candidate.get("fec_status") != "unconfirmed" or not message:
            continue
        item = dict(candidate)
        item["message"] = message
        messages.append(item)
    return messages


def _u32(value):
    return value & 0xFFFFFFFF


def _rotate_left32(value, count):
    return _u32((value << count) | (value >> (32 - count)))


def _lookup3_mix(a, b, c):
    a = _u32(a - c)
    a ^= _rotate_left32(c, 4)
    c = _u32(c + b)
    b = _u32(b - a)
    b ^= _rotate_left32(a, 6)
    a = _u32(a + c)
    c = _u32(c - b)
    c ^= _rotate_left32(b, 8)
    b = _u32(b + a)
    a = _u32(a - c)
    a ^= _rotate_left32(c, 16)
    c = _u32(c + b)
    b = _u32(b - a)
    b ^= _rotate_left32(a, 19)
    a = _u32(a + c)
    c = _u32(c - b)
    c ^= _rotate_left32(b, 4)
    b = _u32(b + a)
    return a, b, c


def _lookup3_final(a, b, c):
    c ^= b
    c = _u32(c - _rotate_left32(b, 14))
    a ^= c
    a = _u32(a - _rotate_left32(c, 11))
    b ^= a
    b = _u32(b - _rotate_left32(a, 25))
    c ^= b
    c = _u32(c - _rotate_left32(b, 16))
    a ^= c
    a = _u32(a - _rotate_left32(c, 4))
    b ^= a
    b = _u32(b - _rotate_left32(a, 14))
    c ^= b
    c = _u32(c - _rotate_left32(b, 24))
    return a, b, c


def wspr_callsign_hash15(callsign):
    """Return WSPR Type 3's 15-bit lookup3 hash, or None for unknown calls."""
    call = str(callsign or "").strip().upper()
    # WSJT-X encloses some resolved Type 3 callsigns in angle brackets.
    # The brackets are display notation, not part of the hashed callsign.
    # Keep unresolved placeholders such as "<...>" unconfirmable: the
    # character validation below rejects their punctuation after unwrapping.
    if call.startswith("<") or call.endswith(">"):
        if len(call) < 3 or not (call.startswith("<") and call.endswith(">")):
            return None
        call = call[1:-1]
    if not call or len(call) < 3 or len(call) > 12:
        return None
    if any(not (char.isascii() and (char.isalnum() or char == "/")) for char in call):
        return None
    if call.count("/") > 1 or call.startswith("/") or call.endswith("/"):
        return None

    key = call.encode("ascii")
    length = len(key)
    a = _u32(0xDEADBEEF + length + 146)
    b = a
    c = a
    offset = 0
    while length - offset > 12:
        a = _u32(a + int.from_bytes(key[offset:offset + 4], "little"))
        b = _u32(b + int.from_bytes(key[offset + 4:offset + 8], "little"))
        c = _u32(c + int.from_bytes(key[offset + 8:offset + 12], "little"))
        a, b, c = _lookup3_mix(a, b, c)
        offset += 12

    remaining = length - offset
    if remaining == 0:
        return c & 0x7FFF
    for index in range(min(remaining, 4)):
        a = _u32(a + (key[offset + index] << (8 * index)))
    for index in range(4, min(remaining, 8)):
        b = _u32(b + (key[offset + index] << (8 * (index - 4))))
    for index in range(8, remaining):
        c = _u32(c + (key[offset + index] << (8 * (index - 8))))
    _, _, c = _lookup3_final(a, b, c)
    return c & 0x7FFF


def matches_reference(candidate, reference, frequency_tolerance_hz):
    message = candidate["message"]
    if int(message.get("type", 0)) != reference["type"]:
        return False
    if int(message.get("power_dbm", -999)) != reference["power_dbm"]:
        return False
    if abs(float(candidate.get("center_hz", 0.0)) - reference["frequency_hz"]) > frequency_tolerance_hz:
        return False
    if reference["type"] == 1:
        return (
            message.get("callsign", "").strip().upper() == reference["callsign"].strip("<>").upper()
            and message.get("locator", "").upper() == reference["locator"].upper()
        )
    if reference["type"] == 2:
        return message.get("callsign", "").strip().upper() == reference["callsign"].strip("<>").upper()

    # Type 3 carries only a 15-bit callsign hash in the payload. A reference
    # row with an unresolved "<...>" callsign cannot confirm that hash.
    expected_hash = wspr_callsign_hash15(reference.get("callsign"))
    try:
        actual_hash = int(message.get("call_hash_15"))
    except (TypeError, ValueError):
        return False
    return (
        expected_hash is not None
        and actual_hash == expected_hash
        and message.get("locator", "").upper() == reference["locator"].upper()
    )


def compare_records(reference_records, glenda_records, frequency_tolerance_hz):
    used_glenda = set()
    matches = []
    missed_reference = []

    for reference in reference_records:
        possible = []
        for index, candidate in enumerate(glenda_records):
            if index in used_glenda:
                continue
            if matches_reference(candidate, reference, frequency_tolerance_hz):
                delta = abs(float(candidate.get("center_hz", 0.0)) - reference["frequency_hz"])
                possible.append((delta, -float(candidate.get("quality_score", 0.0)), index))
        if not possible:
            missed_reference.append(reference)
            continue
        delta, _, chosen = min(possible)
        used_glenda.add(chosen)
        candidate = dict(glenda_records[chosen])
        matches.append({
            "callsign": reference["callsign"],
            "locator": reference["locator"],
            "power_dbm": reference["power_dbm"],
            "reference_frequency_hz": reference["frequency_hz"],
            "glenda_frequency_hz": glenda_records[chosen].get("center_hz"),
            "frequency_delta_hz": delta,
            "glenda_candidate_index": glenda_records[chosen].get("index"),
            "candidate": candidate,
        })

    unmatched_glenda = [
        candidate for index, candidate in enumerate(glenda_records)
        if index not in used_glenda
    ]
    return matches, missed_reference, unmatched_glenda


def run_one(
    glenda_binary,
    wav_path,
    reference_records,
    frequency_tolerance_hz,
    max_candidates,
    decoder="wsprd",
    independent_reference_records=None,
    fano_max_cycles_per_bit=10000,
):
    if decoder == "legacy":
        command = [
            str(glenda_binary), "decode", "-input", str(wav_path), "-decoder", "legacy",
            "-search", "-json", "-max-candidates", str(max_candidates),
        ]
    elif decoder == "wsprd":
        command = [
            str(glenda_binary), "decode", "-input", str(wav_path), "-decoder", "wsprd",
            "-json", "-wsprd-wideband", "-wsprd-max-fine-candidates", str(max_candidates),
            "-wsprd-fano-max-cycles-per-bit", str(fano_max_cycles_per_bit),
        ]
    else:
        raise ValueError("unsupported benchmark decoder: {}".format(decoder))
    started = time.perf_counter()
    process = subprocess.run(command, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
    elapsed_seconds = time.perf_counter() - started
    if process.returncode != 0:
        raise RuntimeError(
            "Glenda failed for {} at candidate limit {} (exit {}): {}".format(
                wav_path.name, max_candidates, process.returncode, process.stderr.strip()
            )
        )
    try:
        report = json.loads(process.stdout)
    except json.JSONDecodeError as exc:
        raise RuntimeError("Glenda did not return valid JSON for {}: {}".format(wav_path.name, exc))

    all_candidates = [dict(candidate) for candidate in report.get("candidates", [])]
    glenda_records = read_glenda_messages(report)
    matches, missed_reference, unmatched_glenda = compare_records(
        reference_records, glenda_records, frequency_tolerance_hz
    )
    primary_matched_indices = {
        item["glenda_candidate_index"] for item in matches
    }

    independent_reference_records = independent_reference_records or []
    independent_candidates = [
        item for item in glenda_records
        if item.get("index") not in primary_matched_indices
    ]
    independent_matches, _, _ = compare_records(
        independent_reference_records, independent_candidates, frequency_tolerance_hz
    )

    match_by_index = {
        item["glenda_candidate_index"]: item for item in matches
    }
    independent_match_by_index = {
        item["glenda_candidate_index"]: item for item in independent_matches
    }
    for candidate in all_candidates:
        candidate_index = candidate.get("index")
        match = match_by_index.get(candidate_index)
        independent_match = independent_match_by_index.get(candidate_index)
        if match is not None:
            candidate["classification"] = "reference_matched"
            candidate["reference_status"] = "matched"
            candidate["reference_match"] = {
                "callsign": match["callsign"],
                "locator": match["locator"],
                "power_dbm": match["power_dbm"],
                "frequency_delta_hz": match["frequency_delta_hz"],
            }
        elif independent_match is not None:
            candidate["classification"] = "extra_independently_confirmed"
            candidate["reference_status"] = "independently_confirmed"
            candidate["independent_reference_match"] = {
                "callsign": independent_match["callsign"],
                "locator": independent_match["locator"],
                "power_dbm": independent_match["power_dbm"],
                "frequency_delta_hz": independent_match["frequency_delta_hz"],
            }
        elif (
            candidate.get("fec_status") == "duplicate"
            or candidate.get("attempt_status") in ("duplicate-message", "duplicate-hypothesis")
        ):
            candidate["classification"] = "duplicate_suppressed"
            candidate["reference_status"] = "duplicate"
        elif candidate.get("message") and candidate.get("fec_status") == "unconfirmed":
            candidate["classification"] = "extra_unique_unverified"
            candidate["reference_status"] = "unmatched"
        else:
            candidate["classification"] = "not_decoded"
            candidate["reference_status"] = "not_decoded"

    return {
        "decoder": decoder,
        "file": wav_path.name,
        "reference_count": len(reference_records),
        "unverifiable_reference_count": sum(
            1 for reference in missed_reference
            if reference.get("type") == 3
            and wspr_callsign_hash15(reference.get("callsign")) is None
        ),
        "independent_reference_count": len(independent_reference_records),
        "candidate_count": report.get("candidate_count", len(all_candidates)),
        "refined_candidates": report.get("refined_candidates", 0),
        "glenda_valid_payloads": len(glenda_records),
        "matched": len(matches),
        "independently_confirmed": len(independent_matches),
        "reference_missed": len(missed_reference),
        "glenda_unmatched": len(unmatched_glenda),
        "elapsed_seconds": elapsed_seconds,
        "decoder_config": {
            "max_candidates": report.get("max_candidates"),
            "max_fine_candidates": report.get("max_fine_candidates"),
            "max_passes": report.get("max_passes"),
            "fano_max_cycles_per_bit": report.get("fano_max_cycles_per_bit"),
            "wideband": report.get("wideband"),
            "more_candidates": report.get("more_candidates"),
            "block_sizes": report.get("block_sizes"),
            "jitter_offsets": report.get("jitter_offsets"),
            "symbol_factor": report.get("symbol_factor"),
            "bit_metric": report.get("bit_metric"),
        },
        "matches": matches,
        "missed_reference": missed_reference,
        "unmatched_glenda": unmatched_glenda,
        "passes": report.get("passes", []),
        # Includes every candidate, including candidates that did not produce
        # a valid payload. Matched candidates retain all the same measurements.
        "candidate_measurements": all_candidates,
        "search": {
            "frequency_step_hz": report.get("frequency_step_hz"),
            "frequency_bins": report.get("frequency_bins"),
            "time_offsets_tried": report.get("time_offsets_tried"),
        },
    }


def parse_fano_cycle_limit(value):
    try:
        limit = int(value)
    except ValueError:
        raise argparse.ArgumentTypeError("Fano cycle limit must be an integer")
    maximum = ((2 ** 32 - 1) - 2) // 81
    if limit < 1 or limit > maximum:
        raise argparse.ArgumentTypeError("Fano cycle limit must be between 1 and {}".format(maximum))
    return limit


def parse_candidate_limits(value):
    try:
        limits = [int(item.strip()) for item in value.split(",") if item.strip()]
    except ValueError:
        raise argparse.ArgumentTypeError("candidate limits must be comma-separated integers")
    if not limits:
        raise argparse.ArgumentTypeError("at least one candidate limit is required")
    if any(limit < 1 or limit > 200 for limit in limits):
        raise argparse.ArgumentTypeError("each candidate limit must be between 1 and 200")
    if len(set(limits)) != len(limits):
        raise argparse.ArgumentTypeError("candidate limits must be unique")
    return limits


def summarize_run(max_candidates, results, skipped, decoder="wsprd"):
    totals = {
        "files_processed": len(results),
        "files_skipped": len(skipped),
        "reference_messages": sum(item["reference_count"] for item in results),
        "unverifiable_reference_messages": sum(item.get("unverifiable_reference_count", 0) for item in results),
        "candidate_count": sum(item["candidate_count"] for item in results),
        "refined_candidates": sum(item["refined_candidates"] for item in results),
        "glenda_valid_payloads": sum(item["glenda_valid_payloads"] for item in results),
        "confirmed_matches": sum(item["matched"] for item in results),
        "reference_missed": sum(item["reference_missed"] for item in results),
        "glenda_unmatched": sum(item["glenda_unmatched"] for item in results),
        "independently_confirmed": sum(item.get("independently_confirmed", 0) for item in results),
        "elapsed_seconds": sum(item["elapsed_seconds"] for item in results),
    }
    classification_counts = {
        "reference_matched": 0,
        "extra_unique_unverified": 0,
        "extra_independently_confirmed": 0,
        "verified_false": 0,
        "duplicate_suppressed": 0,
        "not_decoded": 0,
    }
    attempt_status_counts = {}
    for result in results:
        for candidate in result["candidate_measurements"]:
            classification = candidate.get("classification", "not_decoded")
            if classification in classification_counts:
                classification_counts[classification] += 1
            attempt_status = candidate.get("attempt_status")
            if attempt_status:
                attempt_status_counts[attempt_status] = attempt_status_counts.get(attempt_status, 0) + 1
    totals["classification_counts"] = classification_counts
    totals["attempt_status_counts"] = dict(sorted(attempt_status_counts.items()))

    # Retain the actual decoder configuration, not just the requested
    # fine-sync shortlist limit. This makes quick-mode and narrowed runs
    # visible when benchmark JSON files are compared later.
    configuration_keys = {}
    for result in results:
        config = result.get("decoder_config", {})
        key = json.dumps(config, sort_keys=True)
        configuration_keys[key] = config
    totals["decoder_configurations"] = [
        configuration_keys[key] for key in sorted(configuration_keys)
    ]

    # Summarize the upstream-style block/jitter search as well as payload
    # coverage. These counts make it possible to spot a quick-mode run or a
    # pass-strategy regression from the benchmark JSON alone.
    block_trial_count = 0
    jitter_trial_counts = {}
    block_size_trial_counts = {}
    bit_metric_trial_count = 0
    for result in results:
        for candidate in result["candidate_measurements"]:
            for trial in candidate.get("block_trials", []):
                block_trial_count += 1
                jitter = str(trial.get("jitter_samples", 0))
                block_size = str(trial.get("block_size", 0))
                jitter_trial_counts[jitter] = jitter_trial_counts.get(jitter, 0) + 1
                block_size_trial_counts[block_size] = block_size_trial_counts.get(block_size, 0) + 1
                if trial.get("bit_metric"):
                    bit_metric_trial_count += 1
    totals["block_trial_count"] = block_trial_count
    totals["jitter_trial_counts"] = dict(sorted(
        jitter_trial_counts.items(), key=lambda item: int(item[0])
    ))
    totals["block_size_trial_counts"] = dict(sorted(
        block_size_trial_counts.items(), key=lambda item: int(item[0])
    ))
    totals["bit_metric_trial_count"] = bit_metric_trial_count

    pass_totals = {}
    pass_fields = (
        "candidates_acquired",
        "fine_grid_searches",
        "fine_sync_attempts",
        "fine_synchronized",
        "decode_attempts",
        "block_decode_trials",
        "fano_decoded",
        "fec_decoded",
        "decoded",
        "subtracted",
    )
    for result in results:
        for pass_stats in result.get("passes", []):
            pass_number = int(pass_stats.get("pass", 0)) + 1
            aggregate = pass_totals.setdefault(pass_number, {
                "pass": pass_number,
                "files_with_pass": 0,
                "coarse_max_drift_hz": pass_stats.get("coarse_max_drift_hz"),
                "fine_drift_range_hz": pass_stats.get("fine_drift_range_hz"),
                "min_sync_threshold": pass_stats.get("min_sync_threshold"),
                **{field: 0 for field in pass_fields},
            })
            aggregate["files_with_pass"] += 1
            for field in pass_fields:
                aggregate[field] += int(pass_stats.get(field, 0) or 0)
    totals["pass_totals"] = [pass_totals[key] for key in sorted(pass_totals)]

    candidate_scores = [
        candidate["quality_score"]
        for result in results
        for candidate in result["candidate_measurements"]
        if isinstance(candidate.get("quality_score"), (int, float))
    ]
    totals["mean_candidate_quality_score"] = (
        sum(candidate_scores) / len(candidate_scores) if candidate_scores else None
    )
    totals["verifiable_reference_messages"] = (
        totals["reference_messages"] - totals["unverifiable_reference_messages"]
    )
    totals["seconds_per_file"] = (
        totals["elapsed_seconds"] / len(results) if results else None
    )
    coverage = (
        100.0 * totals["confirmed_matches"] / totals["reference_messages"]
        if totals["reference_messages"] else None
    )
    verifiable_coverage = (
        100.0 * totals["confirmed_matches"] / totals["verifiable_reference_messages"]
        if totals["verifiable_reference_messages"] else None
    )
    return {
        "decoder": decoder,
        "max_candidates": max_candidates,
        "totals": totals,
        "reference_coverage_percent": coverage,
        "verifiable_reference_coverage_percent": verifiable_coverage,
        "skipped_wav_files": skipped,
        "files": results,
    }


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--glenda", default="./glenda-wspr", help="path to glenda-wspr executable")
    parser.add_argument("--wav-dir", default="testwavs", help="directory containing local WAV recordings")
    parser.add_argument("--reference-dir", default="testdata/reference", help="directory containing primary wsprd .txt logs")
    parser.add_argument(
        "--independent-reference-dir",
        help="optional directory of independent receiver .txt logs, named to match the WAV files",
    )
    parser.add_argument("--dial-mhz", type=float, default=14.0956, help="wsprd dial frequency in MHz")
    parser.add_argument("--frequency-tolerance-hz", type=float, default=5.0, help="allowed audio-frequency difference")
    parser.add_argument(
        "--fano-max-cycles-per-bit", type=parse_fano_cycle_limit, default=10000,
        help="maximum native Fano decoder iterations per input bit (default: 10000)",
    )
    parser.add_argument(
        "--decoder", choices=("legacy", "wsprd", "both"), default="wsprd",
        help="decoder to benchmark; for wsprd the candidate limits control the fine-sync shortlist",
    )
    parser.add_argument(
        "--candidate-limits", type=parse_candidate_limits, default=list(DEFAULT_CANDIDATE_LIMITS),
        help="comma-separated candidate limits to compare (default: 8,16,24)",
    )
    parser.add_argument(
        "--max-candidates", type=int,
        help="run a single candidate limit instead of the default comparison (legacy option)",
    )
    parser.add_argument("--output", help="optional path for a machine-readable JSON summary")
    args = parser.parse_args(argv)

    if args.decoder == "legacy" and args.fano_max_cycles_per_bit != 10000:
        parser.error("--fano-max-cycles-per-bit applies only to the native wsprd decoder")

    if args.max_candidates is not None:
        if args.max_candidates < 1 or args.max_candidates > 200:
            parser.error("--max-candidates must be between 1 and 200")
        candidate_limits = [args.max_candidates]
    else:
        candidate_limits = args.candidate_limits

    glenda_binary = Path(args.glenda).expanduser().resolve()
    wav_dir = Path(args.wav_dir).expanduser().resolve()
    reference_dir = Path(args.reference_dir).expanduser().resolve()
    independent_reference_dir = (
        Path(args.independent_reference_dir).expanduser().resolve()
        if args.independent_reference_dir else None
    )
    if not glenda_binary.is_file() or not os.access(str(glenda_binary), os.X_OK):
        parser.error("Glenda executable not found or not executable: {}".format(glenda_binary))
    if not wav_dir.is_dir():
        parser.error("WAV directory not found: {}".format(wav_dir))
    if not reference_dir.is_dir():
        parser.error("reference directory not found: {}".format(reference_dir))
    if independent_reference_dir is not None and not independent_reference_dir.is_dir():
        parser.error("independent reference directory not found: {}".format(independent_reference_dir))
    if not math.isfinite(args.dial_mhz) or args.dial_mhz <= 0:
        parser.error("--dial-mhz must be a positive finite number")
    if not math.isfinite(args.frequency_tolerance_hz) or args.frequency_tolerance_hz <= 0:
        parser.error("--frequency-tolerance-hz must be positive and finite")

    wav_files = sorted(wav_dir.glob("*.wav"))
    if not wav_files:
        parser.error("no .wav files found in {}".format(wav_dir))

    benchmark_inputs = []
    skipped = []
    for wav_path in wav_files:
        reference_path = reference_dir / (wav_path.stem + ".txt")
        if not reference_path.is_file():
            skipped.append(wav_path.name)
            continue
        reference_records = parse_reference_file(reference_path, args.dial_mhz)
        independent_reference_records = []
        if independent_reference_dir is not None:
            independent_path = independent_reference_dir / (wav_path.stem + ".txt")
            if independent_path.is_file():
                independent_reference_records = parse_reference_file(independent_path, args.dial_mhz)
        benchmark_inputs.append((wav_path, reference_records, independent_reference_records))

    decoder_names = ["legacy", "wsprd"] if args.decoder == "both" else [args.decoder]
    decoder_runs = {}
    for decoder_name in decoder_names:
        runs = []
        baseline = None
        for max_candidates in candidate_limits:
            results = []
            for index, (wav_path, reference_records, independent_reference_records) in enumerate(benchmark_inputs, 1):
                result = run_one(
                    glenda_binary, wav_path, reference_records,
                    args.frequency_tolerance_hz, max_candidates, decoder_name,
                    independent_reference_records,
                    args.fano_max_cycles_per_bit,
                )
                results.append(result)
                print(
                    "[{} limit {}/{}] [{}/{}] {}: reference={} candidates={} refined={} valid={} matched={} missed={} elapsed={:.2f}s".format(
                        decoder_name, max_candidates, max(candidate_limits), index, len(benchmark_inputs), wav_path.name,
                        result["reference_count"], result["candidate_count"], result["refined_candidates"],
                        result["glenda_valid_payloads"], result["matched"], result["reference_missed"],
                        result["elapsed_seconds"],
                    )
                )
            run = summarize_run(max_candidates, results, skipped, decoder_name)
            if baseline is None:
                baseline = run
                run["comparison_to_first_limit"] = None
            else:
                base_totals = baseline["totals"]
                totals = run["totals"]
                run["comparison_to_first_limit"] = {
                    "baseline_limit": baseline["max_candidates"],
                    "additional_confirmed_matches": totals["confirmed_matches"] - base_totals["confirmed_matches"],
                    "additional_valid_payloads": totals["glenda_valid_payloads"] - base_totals["glenda_valid_payloads"],
                    "additional_candidates": totals["candidate_count"] - base_totals["candidate_count"],
                    "additional_elapsed_seconds": totals["elapsed_seconds"] - base_totals["elapsed_seconds"],
                }
            runs.append(run)
        decoder_runs[decoder_name] = runs

    summary = {
        "dial_frequency_mhz": args.dial_mhz,
        "frequency_tolerance_hz": args.frequency_tolerance_hz,
        "wav_directory": str(wav_dir),
        "reference_directory": str(reference_dir),
        "independent_reference_directory": (
            str(independent_reference_dir) if independent_reference_dir is not None else None
        ),
        "candidate_limits": candidate_limits,
        "fano_max_cycles_per_bit": args.fano_max_cycles_per_bit,
        "decoders": decoder_runs,
    }
    if len(decoder_names) == 1:
        # Preserve the original top-level runs key for existing consumers.
        summary["decoder"] = decoder_names[0]
        summary["runs"] = decoder_runs[decoder_names[0]]

    for decoder_name, runs in decoder_runs.items():
        print("\n== {} candidate-limit comparison ==".format(decoder_name))
        limit_label = "fine limit" if decoder_name == "wsprd" else "limit"
        print("{:<10}  candidates  refined  valid  matched  extra  indep  missed  coverage  elapsed".format(limit_label))
        for run in runs:
            totals = run["totals"]
            classes = totals["classification_counts"]
            coverage = run["reference_coverage_percent"]
            print("{:>10}  {:>10}  {:>7}  {:>5}  {:>7}  {:>5}  {:>5}  {:>6}  {:>7}  {:>7.1f}s".format(
                run["max_candidates"], totals["candidate_count"], totals["refined_candidates"],
                totals["glenda_valid_payloads"], totals["confirmed_matches"],
                classes["extra_unique_unverified"], classes["extra_independently_confirmed"],
                totals["reference_missed"],
                "n/a" if coverage is None else "{:.1f}%".format(coverage), totals["elapsed_seconds"],
            ))
            comparison = run.get("comparison_to_first_limit")
            if comparison is not None:
                print("           versus {}: {:+d} confirmed, {:+d} valid, {:+.1f}s".format(
                    comparison["baseline_limit"], comparison["additional_confirmed_matches"],
                    comparison["additional_valid_payloads"], comparison["additional_elapsed_seconds"],
                ))
    print("Unmatched valid payloads are extra_unique_unverified, not false positives.")
    print("extra_independently_confirmed and verified_false require separate evidence and are not inferred.")
    print("candidate_measurements contains every decoder attempt represented in the CLI report.")

    if args.output:
        output_path = Path(args.output).expanduser()
        output_path.parent.mkdir(parents=True, exist_ok=True)
        output_path.write_text(json.dumps(summary, indent=2) + "\n")
        print("JSON summary written to {}".format(output_path))
    return 0


if __name__ == "__main__":
    sys.exit(main())
