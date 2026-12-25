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
echo "== Automatic timing/frequency search =="
SEARCH_OUTPUT=$("$TMP/glenda-wspr" decode -input "$TMP/decode-test.wav" -search)
printf '%s\n' "$SEARCH_OUTPUT"
printf '%s\n' "$SEARCH_OUTPUT" | grep -q 'Candidates (pre-FEC): 1'
printf '%s\n' "$SEARCH_OUTPUT" | grep -q 'Centre frequency:  1500.'
printf '%s\n' "$SEARCH_OUTPUT" | grep -q 'FEC decode:        success'
printf '%s\n' "$SEARCH_OUTPUT" | grep -q 'Callsign:          PD2K'
printf '%s\n' "$SEARCH_OUTPUT" | grep -q 'Locator:           JO21'

echo
echo "PASS: soft demodulation, Fano FEC decoding and automatic WSPR search"
