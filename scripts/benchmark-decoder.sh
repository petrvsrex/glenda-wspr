#!/bin/sh
# Compare Glenda-WSPR against precomputed WSJT-X reference logs.
# Set WSPR_BENCH_DECODER=legacy|wsprd|both; default is legacy.
# Optional second receiver logs: WSPR_BENCH_INDEPENDENT_REFERENCE_DIR=/path/to/logs.
# Usage: scripts/benchmark-decoder.sh [wav-directory] [reference-directory]
set -eu

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
WAV_DIR=${1:-testwavs}
REFERENCE_DIR=${2:-testdata/reference}
GLENDA_WSPR=${GLENDA_WSPR:-$ROOT/glenda-wspr}

cd "$ROOT"

if ! command -v python3 >/dev/null 2>&1; then
    echo "python3 is required for benchmark reporting" >&2
    exit 1
fi

if [ ! -x "$GLENDA_WSPR" ]; then
    echo "Building glenda-wspr..."
    go build -o "$GLENDA_WSPR" ./cmd/glenda-wspr
fi

set -- \
    --decoder "${WSPR_BENCH_DECODER:-legacy}" \
    --glenda "$GLENDA_WSPR" \
    --wav-dir "$WAV_DIR" \
    --reference-dir "$REFERENCE_DIR" \
    --dial-mhz "${WSPR_DIAL_MHZ:-14.0956}" \
    --frequency-tolerance-hz "${WSPR_BENCH_FREQ_TOLERANCE_HZ:-5.0}" \
    --candidate-limits "${WSPR_BENCH_CANDIDATE_LIMITS:-8,16,24}"

# Retain the old environment variable as a single-limit override.
if [ -n "${WSPR_BENCH_MAX_CANDIDATES:-}" ]; then
    set -- "$@" --max-candidates "$WSPR_BENCH_MAX_CANDIDATES"
fi

if [ -n "${WSPR_BENCH_INDEPENDENT_REFERENCE_DIR:-}" ]; then
    set -- "$@" --independent-reference-dir "$WSPR_BENCH_INDEPENDENT_REFERENCE_DIR"
fi

if [ -n "${WSPR_BENCH_OUTPUT:-}" ]; then
    set -- "$@" --output "$WSPR_BENCH_OUTPUT"
fi

exec python3 "$ROOT/scripts/benchmark-decoder.py" "$@"
