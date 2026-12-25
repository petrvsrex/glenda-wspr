#!/bin/sh
# End-to-end encoder tests for glenda-wspr.
# Generates Type 1, Type 2 and Type 3 WAV files and verifies them with wsprd.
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
echo "== Type 1 162-symbol reference-vector test =="
go test ./internal/wspr -run '^TestEncodeType1KnownVector$' -count=1 -v
echo
echo "== Type 3 independent callsign-hash reference tests =="
go test ./internal/wspr -run '^(TestType3CallsignHashKnownVectors|TestType3CallsignHashNormalization|TestPackType3UsesReferenceCallsignHash)$' -count=1 -v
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

run_decode_test() {
    test_name=$1
    message_type=$2
    call=$3
    grid=$4
    requested_power=$5
    encoded_power=$6
    wav="$TEST_DIR/${test_name}.wav"

    echo "--- Type $message_type: $call ${grid:-<no locator>} ${requested_power} dBm (encoded $encoded_power dBm)"
    if [ -n "$grid" ]; then
        if ! "$GLENDA_WSPR" encode -type "$message_type" -call "$call" \
            -grid "$grid" -power "$requested_power" -output "$wav"; then
            echo "FAIL: encoder returned an error" >&2
            failed=$((failed + 1))
            return
        fi
    else
        if ! "$GLENDA_WSPR" encode -type "$message_type" -call "$call" \
            -power "$requested_power" -output "$wav"; then
            echo "FAIL: encoder returned an error" >&2
            failed=$((failed + 1))
            return
        fi
    fi

    if [ ! -s "$wav" ]; then
        echo "FAIL: WAV file was not created or is empty" >&2
        failed=$((failed + 1))
        return
    fi

    decode_output=$(cd "$TEST_DIR" && "$WSPR_DECODER" -wf "$WSPR_DIAL_MHZ" "$wav" 2>&1) || {
        echo "FAIL: wsprd returned an error" >&2
        printf '%s\n' "$decode_output"
        failed=$((failed + 1))
        return
    }

    case "$message_type" in
        1)
            if printf '%s\n' "$decode_output" | awk \
                -v call="$call" -v grid="$grid" -v power="$encoded_power" \
                'NF >= 8 && $6 == call && $7 == grid && $8 == power { found=1 }
                 END { exit(found ? 0 : 1) }'; then
                echo "PASS: wsprd decoded Type 1 $call $grid $encoded_power"
                passed=$((passed + 1))
            else
                echo "FAIL: expected Type 1 $call $grid $encoded_power was not found" >&2
                printf '%s\n' "$decode_output"
                failed=$((failed + 1))
            fi
            ;;
        2)
            # Type 2 has no locator. Search for the compound callsign token
            # and the reported power, without depending on wsprd's blank grid column.
            if printf '%s\n' "$decode_output" | awk \
                -v call="$call" -v power="$encoded_power" \
                '{ for (i=1; i<=NF; i++) if ($i == call && $NF == power) found=1 }
                 END { exit(found ? 0 : 1) }'; then
                echo "PASS: wsprd decoded Type 2 $call $encoded_power"
                passed=$((passed + 1))
            else
                echo "FAIL: expected Type 2 $call $encoded_power was not found" >&2
                printf '%s\n' "$decode_output"
                failed=$((failed + 1))
            fi
            ;;
        3)
            # A decoder without a previously learned hash may display <...>
            # instead of the callsign. The six-character locator and power
            # are still independently checkable.
            if printf '%s\n' "$decode_output" | awk \
                -v grid="$grid" -v power="$encoded_power" \
                '{ has_grid=0; for (i=1; i<=NF; i++) if ($i == grid) has_grid=1
                   if (has_grid && $NF == power) found=1 }
                 END { exit(found ? 0 : 1) }'; then
                echo "PASS: wsprd decoded Type 3 locator $grid, power $encoded_power (callsign may be hashed)"
                passed=$((passed + 1))
            else
                echo "FAIL: expected Type 3 locator $grid and power $encoded_power were not found" >&2
                printf '%s\n' "$decode_output"
                failed=$((failed + 1))
            fi
            ;;
    esac
    echo
}

# Type 1: the original six cases, including power correction.
run_decode_test t1-pd2k 1 PD2K JO21 10 10
run_decode_test t1-k1abc 1 K1ABC FN42 37 37
run_decode_test t1-dl1abc 1 DL1ABC IO91 23 23
run_decode_test t1-g4xyz 1 G4XYZ JO62 22 23
run_decode_test t1-pa3xyz 1 PA3XYZ JO22 24 23
run_decode_test t1-w1aw 1 W1AW FN31 59 60

# Type 2: prefix, one-character suffix and numeric suffix forms.
run_decode_test t2-prefix 2 PJ4/K1ABC "" 37 37
run_decode_test t2-suffix 2 K1ABC/P "" 37 37
run_decode_test t2-numeric-suffix 2 K1ABC/12 "" 37 37

# Type 3: standard and compound callsigns with six-character locators.
run_decode_test t3-standard 3 K1ABC FN42AX 37 37
run_decode_test t3-compound 3 PJ4/K1ABC FK52UD 37 37
run_decode_test t3-long-compound 3 K1ABC/QRP FN42AX 37 37

echo "Results: $passed passed, $failed failed"
[ "$failed" -eq 0 ]
