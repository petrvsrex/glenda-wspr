#!/bin/sh
# Run one full native-wsprd benchmark configuration against the reference corpus.
# The decoder's acquisition pool defaults to 200 candidates; this sets the
# fine-sync shortlist to the same maximum so it does not truncate that pool.
# Usage: scripts/benchmark-wsprd-full.sh [wav-directory] [reference-directory]
set -eu

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
ROOT_DIR=$(CDPATH= cd -- "$SCRIPT_DIR/.." && pwd)

# Force exactly one native-wsprd run. Do not inherit a prior 8/16/24 sweep.
export WSPR_BENCH_DECODER=wsprd
export WSPR_BENCH_MAX_CANDIDATES=200
unset WSPR_BENCH_CANDIDATE_LIMITS || true

if [ -z "${WSPR_BENCH_OUTPUT:-}" ]; then
    WSPR_BENCH_OUTPUT="$ROOT_DIR/benchmark-wsprd-full.json"
fi
export WSPR_BENCH_OUTPUT

printf '%s\n' 'Native wsprd full-corpus benchmark'
printf '%s\n' '  Decoder:              wsprd only'
printf '%s\n' '  Acquisition pool:    default (200 candidates)'
printf '%s\n' '  Fine-sync shortlist: 200 candidates per pass'
printf '%s\n' '  Decode passes:       decoder default (3)'
printf '  JSON report:         %s\n\n' "$WSPR_BENCH_OUTPUT"
printf '%s\n' 'The benchmark will print per-file results followed by an aggregate coverage summary.'
printf '\n'

exec "$SCRIPT_DIR/benchmark-decoder.sh" "$@"
