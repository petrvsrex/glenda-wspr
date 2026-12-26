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


def matches_reference(candidate, reference, frequency_tolerance_hz, time_tolerance_seconds=1.0):
    message = candidate["message"]
    if int(message.get("type", 0)) != reference["type"]:
        return False
    if int(message.get("power_dbm", -999)) != reference["power_dbm"]:
        return False
    if abs(float(candidate.get("center_hz", 0.0)) - reference["frequency_hz"]) > frequency_tolerance_hz:
        return False
    if abs(float(candidate.get("start_seconds", 0.0)) - reference["dt_seconds"]) > time_tolerance_seconds:
        return False

    if reference["type"] == 1:
        return (
            message.get("callsign", "").strip().upper() == reference["callsign"].strip("<>").upper()
            and message.get("locator", "").upper() == reference["locator"].upper()
        )
    if reference["type"] == 2:
        return message.get("callsign", "").strip().upper() == reference["callsign"].strip("<>").upper()
    # Type 3 transmits a 15-bit callsign hash. WSJT-X's reference log may show
    # an unknown-hash marker or a learned callsign; compare locator, power and
    # measured audio frequency rather than inventing a hash mapping.
    return message.get("locator", "").upper() == reference["locator"].upper()


def compare_records(reference_records, glenda_records, frequency_tolerance_hz, time_tolerance_seconds=1.0):
    used_glenda = set()
    matches = []
    missed_reference = []

    for reference in reference_records:
        possible = []
        for index, candidate in enumerate(glenda_records):
            if index in used_glenda:
                continue
            if matches_reference(candidate, reference, frequency_tolerance_hz, time_tolerance_seconds):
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


def run_one(glenda_binary, wav_path, reference_records, frequency_tolerance_hz, max_candidates, decoder="legacy", time_tolerance_seconds=1.0):
    if decoder == "legacy":
        command = [
            str(glenda_binary), "decode", "-input", str(wav_path), "-decoder", "legacy",
            "-search", "-json", "-max-candidates", str(max_candidates),
        ]
    elif decoder == "wsprd":
        command = [
            str(glenda_binary), "decode", "-input", str(wav_path), "-decoder", "wsprd",
            "-json", "-wsprd-wideband", "-wsprd-max-fine-candidates", str(max_candidates),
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
        reference_records, glenda_records, frequency_tolerance_hz, time_tolerance_seconds
    )

    match_by_index = {
        item["glenda_candidate_index"]: item for item in matches
    }
    for candidate in all_candidates:
        match = match_by_index.get(candidate.get("index"))
        if match is not None:
            candidate["reference_status"] = "matched"
            candidate["reference_match"] = {
                "callsign": match["callsign"],
                "locator": match["locator"],
                "power_dbm": match["power_dbm"],
                "frequency_delta_hz": match["frequency_delta_hz"],
            }
        elif candidate.get("message"):
            candidate["reference_status"] = "unmatched"
        else:
            candidate["reference_status"] = "not_decoded"

    return {
        "decoder": decoder,
        "file": wav_path.name,
        "reference_count": len(reference_records),
        "candidate_count": report.get("candidate_count", len(all_candidates)),
        "refined_candidates": report.get("refined_candidates", 0),
        "glenda_valid_payloads": len(glenda_records),
        "matched": len(matches),
        "reference_missed": len(missed_reference),
        "glenda_unmatched": len(unmatched_glenda),
        "elapsed_seconds": elapsed_seconds,
        "matches": matches,
        "missed_reference": missed_reference,
        "unmatched_glenda": unmatched_glenda,
        # Includes every candidate, including candidates that did not produce
        # a valid payload. Matched candidates retain all the same measurements.
        "candidate_measurements": all_candidates,
        "search": {
            "frequency_step_hz": report.get("frequency_step_hz"),
            "frequency_bins": report.get("frequency_bins"),
            "time_offsets_tried": report.get("time_offsets_tried"),
        },
    }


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


def summarize_run(max_candidates, results, skipped, decoder="legacy"):
    totals = {
        "files_processed": len(results),
        "files_skipped": len(skipped),
        "reference_messages": sum(item["reference_count"] for item in results),
        "candidate_count": sum(item["candidate_count"] for item in results),
        "refined_candidates": sum(item["refined_candidates"] for item in results),
        "glenda_valid_payloads": sum(item["glenda_valid_payloads"] for item in results),
        "confirmed_matches": sum(item["matched"] for item in results),
        "reference_missed": sum(item["reference_missed"] for item in results),
        "glenda_unmatched": sum(item["glenda_unmatched"] for item in results),
        "elapsed_seconds": sum(item["elapsed_seconds"] for item in results),
    }
    candidate_scores = [
        candidate["quality_score"]
        for result in results
        for candidate in result["candidate_measurements"]
        if isinstance(candidate.get("quality_score"), (int, float))
    ]
    totals["mean_candidate_quality_score"] = (
        sum(candidate_scores) / len(candidate_scores) if candidate_scores else None
    )
    totals["seconds_per_file"] = (
        totals["elapsed_seconds"] / len(results) if results else None
    )
    coverage = (
        100.0 * totals["confirmed_matches"] / totals["reference_messages"]
        if totals["reference_messages"] else None
    )
    return {
        "decoder": decoder,
        "max_candidates": max_candidates,
        "totals": totals,
        "reference_coverage_percent": coverage,
        "skipped_wav_files": skipped,
        "files": results,
    }


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--glenda", default="./glenda-wspr", help="path to glenda-wspr executable")
    parser.add_argument("--wav-dir", default="testwavs", help="directory containing local WAV recordings")
    parser.add_argument("--reference-dir", default="testdata/reference", help="directory containing wsprd .txt logs")
    parser.add_argument("--dial-mhz", type=float, default=14.0956, help="wsprd dial frequency in MHz")
    parser.add_argument("--frequency-tolerance-hz", type=float, default=5.0, help="allowed audio-frequency difference")
    parser.add_argument("--time-tolerance-seconds", type=float, default=1.0, help="allowed first-symbol timing difference for reference matching")
    parser.add_argument(
        "--decoder", choices=("legacy", "wsprd", "both"), default="legacy",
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

    if args.max_candidates is not None:
        if args.max_candidates < 1 or args.max_candidates > 200:
            parser.error("--max-candidates must be between 1 and 200")
        candidate_limits = [args.max_candidates]
    else:
        candidate_limits = args.candidate_limits

    glenda_binary = Path(args.glenda).expanduser().resolve()
    wav_dir = Path(args.wav_dir).expanduser().resolve()
    reference_dir = Path(args.reference_dir).expanduser().resolve()
    if not glenda_binary.is_file() or not os.access(str(glenda_binary), os.X_OK):
        parser.error("Glenda executable not found or not executable: {}".format(glenda_binary))
    if not wav_dir.is_dir():
        parser.error("WAV directory not found: {}".format(wav_dir))
    if not reference_dir.is_dir():
        parser.error("reference directory not found: {}".format(reference_dir))
    if not math.isfinite(args.dial_mhz) or args.dial_mhz <= 0:
        parser.error("--dial-mhz must be a positive finite number")
    if not math.isfinite(args.frequency_tolerance_hz) or args.frequency_tolerance_hz <= 0:
        parser.error("--frequency-tolerance-hz must be positive and finite")
    if not math.isfinite(args.time_tolerance_seconds) or args.time_tolerance_seconds <= 0:
        parser.error("--time-tolerance-seconds must be positive and finite")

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
        benchmark_inputs.append((wav_path, reference_records))

    decoder_names = ["legacy", "wsprd"] if args.decoder == "both" else [args.decoder]
    decoder_runs = {}
    for decoder_name in decoder_names:
        runs = []
        baseline = None
        for max_candidates in candidate_limits:
            results = []
            for index, (wav_path, reference_records) in enumerate(benchmark_inputs, 1):
                result = run_one(
                    glenda_binary, wav_path, reference_records,
                    args.frequency_tolerance_hz, max_candidates, decoder_name, args.time_tolerance_seconds,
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
        "time_tolerance_seconds": args.time_tolerance_seconds,
        "time_tolerance_seconds": args.time_tolerance_seconds,
        "wav_directory": str(wav_dir),
        "reference_directory": str(reference_dir),
        "candidate_limits": candidate_limits,
        "decoders": decoder_runs,
    }
    if len(decoder_names) == 1:
        # Preserve the original top-level runs key for existing consumers.
        summary["decoder"] = decoder_names[0]
        summary["runs"] = decoder_runs[decoder_names[0]]

    for decoder_name, runs in decoder_runs.items():
        print("\n== {} candidate-limit comparison ==".format(decoder_name))
        limit_label = "fine limit" if decoder_name == "wsprd" else "limit"
        print("{:<10}  candidates  refined  valid  matched  missed  coverage  elapsed".format(limit_label))
        for run in runs:
            totals = run["totals"]
            coverage = run["reference_coverage_percent"]
            print("{:>10}  {:>10}  {:>7}  {:>5}  {:>7}  {:>6}  {:>7}  {:>7.1f}s".format(
                run["max_candidates"], totals["candidate_count"], totals["refined_candidates"],
                totals["glenda_valid_payloads"], totals["confirmed_matches"], totals["reference_missed"],
                "n/a" if coverage is None else "{:.1f}%".format(coverage), totals["elapsed_seconds"],
            ))
            comparison = run.get("comparison_to_first_limit")
            if comparison is not None:
                print("           versus {}: {:+d} confirmed, {:+d} valid, {:+.1f}s".format(
                    comparison["baseline_limit"], comparison["additional_confirmed_matches"],
                    comparison["additional_valid_payloads"], comparison["additional_elapsed_seconds"],
                ))
    print("Glenda-unmatched means 'not found in the WSJT-X log'; it is not automatically a false positive.")
    print("candidate_measurements contains every decoder attempt represented in the CLI report.")

    if args.output:
        output_path = Path(args.output).expanduser()
        output_path.parent.mkdir(parents=True, exist_ok=True)
        output_path.write_text(json.dumps(summary, indent=2) + "\n")
        print("JSON summary written to {}".format(output_path))
    return 0


if __name__ == "__main__":
    sys.exit(main())
