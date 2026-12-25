#!/usr/bin/env python3
"""Compare Glenda-WSPR decoded messages with WSJT-X reference logs.

The script uses only the Python standard library. It does not invoke WSJT-X;
the reference text files must already have been generated with wsprd.
"""

import argparse
import json
import math
import os
import re
import subprocess
import sys
from pathlib import Path


TIME_RE = re.compile(r"^\d{4}$")


def parse_reference_file(path, dial_frequency_mhz):
    records = []
    for line_number, raw in enumerate(path.read_text(errors="replace").splitlines(), 1):
        fields = raw.split()
        if len(fields) < 7 or not TIME_RE.match(fields[0]):
            continue
        try:
            frequency_mhz = float(fields[3])
            power_dbm = int(fields[-1])
        except (ValueError, IndexError):
            continue

        if len(fields) >= 8:
            callsign, locator = fields[-3], fields[-2]
        else:
            callsign, locator = fields[-2], ""

        message_type = 3 if len(locator) == 6 or callsign.startswith("<") else (2 if not locator else 1)
        records.append({
            "time": fields[0],
            "snr_db": int(fields[1]),
            "dt_seconds": float(fields[2]),
            "frequency_mhz": frequency_mhz,
            "frequency_hz": (frequency_mhz - dial_frequency_mhz) * 1_000_000.0,
            "drift": int(fields[4]),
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
    # Type 3 transmits a 15-bit callsign hash. WSJT-X's reference log may show
    # an unknown-hash marker or a learned callsign; compare locator, power and
    # the measured audio-frequency position rather than inventing a hash map.
    return message.get("locator", "").upper() == reference["locator"].upper()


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
                possible.append((delta, -float(candidate.get("sync_energy_score", 0.0)), index))
        if not possible:
            missed_reference.append(reference)
            continue
        delta, _, chosen = min(possible)
        used_glenda.add(chosen)
        matches.append({
            "callsign": reference["callsign"],
            "locator": reference["locator"],
            "power_dbm": reference["power_dbm"],
            "reference_frequency_hz": reference["frequency_hz"],
            "glenda_frequency_hz": glenda_records[chosen].get("center_hz"),
            "frequency_delta_hz": delta,
            "glenda_candidate_index": glenda_records[chosen].get("index"),
        })

    unmatched_glenda = [
        candidate for index, candidate in enumerate(glenda_records)
        if index not in used_glenda
    ]
    return matches, missed_reference, unmatched_glenda


def run_one(glenda_binary, wav_path, reference_path, dial_frequency_mhz,
            frequency_tolerance_hz, max_candidates):
    command = [
        str(glenda_binary), "decode", "-input", str(wav_path), "-search", "-json",
        "-max-candidates", str(max_candidates),
    ]
    process = subprocess.run(command, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
    if process.returncode != 0:
        raise RuntimeError(
            "Glenda failed for {} (exit {}): {}".format(
                wav_path.name, process.returncode, process.stderr.strip()
            )
        )
    try:
        report = json.loads(process.stdout)
    except json.JSONDecodeError as exc:
        raise RuntimeError("Glenda did not return valid JSON for {}: {}".format(wav_path.name, exc))

    reference_records = parse_reference_file(reference_path, dial_frequency_mhz)
    glenda_records = read_glenda_messages(report)
    matches, missed_reference, unmatched_glenda = compare_records(
        reference_records, glenda_records, frequency_tolerance_hz
    )
    return {
        "file": wav_path.name,
        "reference_count": len(reference_records),
        "glenda_valid_payloads": len(glenda_records),
        "matched": len(matches),
        "reference_missed": len(missed_reference),
        "glenda_unmatched": len(unmatched_glenda),
        "matches": matches,
        "missed_reference": missed_reference,
        "unmatched_glenda": unmatched_glenda,
        "search": {
            "candidates": len(report.get("candidates", [])),
            "refined_candidates": report.get("refined_candidates", 0),
            "frequency_step_hz": report.get("frequency_step_hz"),
        },
    }


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--glenda", default="./glenda-wspr", help="path to glenda-wspr executable")
    parser.add_argument("--wav-dir", default="testwavs", help="directory containing local WAV recordings")
    parser.add_argument("--reference-dir", default="testdata/reference", help="directory containing wsprd .txt logs")
    parser.add_argument("--dial-mhz", type=float, default=14.0956, help="wsprd dial frequency in MHz")
    parser.add_argument("--frequency-tolerance-hz", type=float, default=5.0, help="allowed audio-frequency difference")
    parser.add_argument("--max-candidates", type=int, default=24, help="maximum Glenda candidates per WAV")
    parser.add_argument("--output", help="optional path for a machine-readable JSON summary")
    args = parser.parse_args(argv)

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
    if args.max_candidates <= 0:
        parser.error("--max-candidates must be positive")

    wav_files = sorted(wav_dir.glob("*.wav"))
    if not wav_files:
        parser.error("no .wav files found in {}".format(wav_dir))

    results = []
    skipped = []
    for index, wav_path in enumerate(wav_files, 1):
        reference_path = reference_dir / (wav_path.stem + ".txt")
        if not reference_path.is_file():
            skipped.append(wav_path.name)
            print("[{}/{}] {}: SKIP (no matching reference log)".format(index, len(wav_files), wav_path.name))
            continue
        result = run_one(
            glenda_binary, wav_path, reference_path, args.dial_mhz,
            args.frequency_tolerance_hz, args.max_candidates,
        )
        results.append(result)
        print(
            "[{}/{}] {}: reference={} Glenda-valid={} confirmed-match={} reference-missed={} Glenda-unmatched={}".format(
                index, len(wav_files), wav_path.name, result["reference_count"],
                result["glenda_valid_payloads"], result["matched"],
                result["reference_missed"], result["glenda_unmatched"],
            )
        )

    totals = {
        "files_processed": len(results),
        "files_skipped": len(skipped),
        "reference_messages": sum(item["reference_count"] for item in results),
        "glenda_valid_payloads": sum(item["glenda_valid_payloads"] for item in results),
        "confirmed_matches": sum(item["matched"] for item in results),
        "reference_missed": sum(item["reference_missed"] for item in results),
        "glenda_unmatched": sum(item["glenda_unmatched"] for item in results),
    }
    summary = {
        "dial_frequency_mhz": args.dial_mhz,
        "frequency_tolerance_hz": args.frequency_tolerance_hz,
        "wav_directory": str(wav_dir),
        "reference_directory": str(reference_dir),
        "totals": totals,
        "skipped_wav_files": skipped,
        "files": results,
    }
    print("\n== Benchmark totals ==")
    for key, value in totals.items():
        print("{:<24} {}".format(key + ":", value))
    if totals["reference_messages"]:
        coverage = 100.0 * totals["confirmed_matches"] / totals["reference_messages"]
        print("{:<24} {:.1f}%".format("reference coverage:", coverage))
    print("Glenda-unmatched means 'not found in the WSJT-X log'; it is not automatically a false positive.")

    if args.output:
        output_path = Path(args.output).expanduser()
        output_path.parent.mkdir(parents=True, exist_ok=True)
        output_path.write_text(json.dumps(summary, indent=2) + "\n")
        print("JSON summary written to {}".format(output_path))
    return 0


if __name__ == "__main__":
    sys.exit(main())
