#!/bin/sh
# End-to-end encoder tests for glenda-wspr.
# Generates several Type 1 WAV files and verifies them with WSJT-X's wsprd.
# No RF hardware is used; all tests are offline.

set -eu

GLENDA_WSPR=${GLENDA_WSPR:-./glenda-wspr}
WSPR_DIAL_MHZ=${WSPR_DIAL_MHZ:-14.0956}

if [ ! -x "$GLENDA_WSPR" ]; then
    echo "Building glenda-wspr..."
    go build -o "$GLENDA_WSPR" ./cmd/glenda-wspr
fi

if [ -z "${WSPR_DECODER:-}" ]; then
    if [ -x "/Applications/wsjtx.app/Contents/MacOS/wsprd" ]; then
        WSPR_DECODER="/Applications/wsjtx.app/Contents/MacOS/wsprd"
    elif command -v wsprd >/dev/null 2>&1; then
        WSPR_DECODER=$(command -v wsprd)
    else
        echo "Could not find wsprd. Set WSPR_DECODER to its full path." >&2
        exit 1
    fi
fi

if [ ! -x "$WSPR_DECODER" ]; then
    echo "wsprd is not executable: $WSPR_DECODER" >&2
    exit 1
fi

echo "== Go tests =="
go test ./...
echo
echo "== 162-symbol reference-vector test =="
go test ./internal/wspr -run '^TestEncodeType1KnownVector$' -count=1 -v
echo
echo "== Independent WSJT-X decode tests =="
echo "Decoder: $WSPR_DECODER"
echo "Dial frequency: $WSPR_DIAL_MHZ MHz"
echo

TMP_BASE=${TMPDIR:-/tmp}
TEST_DIR=$(mktemp -d "${TMP_BASE%/}/glenda-wspr-test.XXXXXX")
trap 'rm -rf "$TEST_DIR"' EXIT HUP INT TERM

passed=0
failed=0

# Columns: callsign, locator, requested power, expected encoded power.
# The expected power includes WSPR's representable-power correction.
while read -r call grid requested_power encoded_power; do
    [ -n "$call" ] || continue
    wav="$TEST_DIR/${call}-${grid}-${requested_power}.wav"

    echo "--- $call $grid $requested_power dBm (encoded $encoded_power dBm)"
    if ! "$GLENDA_WSPR" encode \
        -call "$call" \
        -grid "$grid" \
        -power "$requested_power" \
        -output "$wav"; then
        echo "FAIL: encoder returned an error" >&2
        failed=$((failed + 1))
        continue
    fi

    if [ ! -s "$wav" ]; then
        echo "FAIL: WAV file was not created or is empty" >&2
        failed=$((failed + 1))
        continue
    fi

    decode_output=$(cd "$TEST_DIR" && "$WSPR_DECODER" -wf "$WSPR_DIAL_MHZ" "$wav" 2>&1) || {
        echo "FAIL: wsprd returned an error" >&2
        printf '%s\n' "$decode_output"
        failed=$((failed + 1))
        continue
    }

    if printf '%s\n' "$decode_output" | awk \
        -v call="$call" -v grid="$grid" -v power="$encoded_power" \
        'NF >= 8 && $6 == call && $7 == grid && $8 == power { found=1 }
         END { exit(found ? 0 : 1) }'; then
        echo "PASS: wsprd decoded $call $grid $encoded_power"
        passed=$((passed + 1))
    else
        echo "FAIL: expected $call $grid $encoded_power was not found" >&2
        printf '%s\n' "$decode_output"
        failed=$((failed + 1))
    fi
    echo
done <<'CASES'
PD2K   JO21 10 10
K1ABC  FN42 37 37
DL1ABC IO91 23 23
G4XYZ  JO62 22 23
PA3XYZ JO22 24 23
W1AW   FN31 59 60
CASES

echo "Results: $passed passed, $failed failed"
[ "$failed" -eq 0 ]
