#!/bin/sh
set -eu

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
TMP=${TMPDIR:-/tmp}/glenda-wspr-decoder-test.$$
trap 'rm -rf "$TMP"' EXIT HUP INT TERM
mkdir -p "$TMP"

cd "$ROOT"

echo "== Go decoder/WAV tests =="
go test ./internal/wav ./internal/dsp ./cmd/glenda-wspr

echo
echo "== Build host executable =="
go build -o "$TMP/glenda-wspr" ./cmd/glenda-wspr

echo
echo "== Encode clean symbol-aligned test WAV =="
"$TMP/glenda-wspr" encode \
    -call PD2K \
    -grid JO21 \
    -power 10 \
    -output "$TMP/decode-test.wav"

echo
echo "== Demodulate symbols =="
OUTPUT=$("$TMP/glenda-wspr" decode -input "$TMP/decode-test.wav")
printf '%s\n' "$OUTPUT"
printf '%s\n' "$OUTPUT" | grep -q 'Sync-bit matches:    162/162'
printf '%s\n' "$OUTPUT" | grep -q 'Demodulated symbols: 162'

echo
echo "PASS: all 162 symbols demodulated with 162/162 sync-bit matches"
