#!/bin/sh
# Compare Glenda-WSPR against precomputed WSJT-X reference logs.
# Set WSPR_BENCH_DECODER=legacy|wsprd|both; default is legacy.
# Optional second receiver logs: WSPR_BENCH_INDEPENDENT_REFERENCE_DIR=/path/to/logs.
# Usage: scripts/benchmark-decoder.sh [wav-directory] [reference-directory]
set -eu

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
WAV_DIR=${1:-testwavs}
REFERENCE_DIR=${2:-testdata/reference}
GLENDA_WSPR_OVERRIDE=${GLENDA_WSPR:-}
if [ -z "$GLENDA_WSPR_OVERRIDE" ]; then
    GLENDA_WSPR="$ROOT/glenda-wspr"
else
    GLENDA_WSPR=$GLENDA_WSPR_OVERRIDE
fi

cd "$ROOT"

if ! command -v python3 >/dev/null 2>&1; then
    echo "python3 is required for benchmark reporting" >&2
    exit 1
fi

if [ -z "$GLENDA_WSPR_OVERRIDE" ]; then
    # Always rebuild the default binary. An executable left by an earlier
    # checkout may not contain the decoder changes being benchmarked.
    if ! command -v go >/dev/null 2>&1; then
        echo "go is required to build the current benchmark binary" >&2
        exit 1
    fi
    echo "Building current glenda-wspr..."
    go build -o "$GLENDA_WSPR" ./cmd/glenda-wspr
elif [ ! -x "$GLENDA_WSPR" ]; then
    echo "GLENDA_WSPR does not name an executable: $GLENDA_WSPR" >&2
    exit 1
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
