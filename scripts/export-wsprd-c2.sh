#!/bin/sh
# Export the wsprd residual after pass 1 (that is, after pass-1 subtraction).
# Usage: ./scripts/export-wsprd-c2.sh [input.wav] [output-directory]
# Override wsprd with: WSPRD=/path/to/wsprd ./scripts/export-wsprd-c2.sh ...

set -eu

WSPRD=${WSPRD:-/Applications/wsjtx.app/Contents/MacOS/wsprd}
WAV=${1:-testwavs/170821_1734.wav}
OUTDIR=${2:-testwavs/c2-reference}

if [ ! -x "$WSPRD" ]; then
    echo "Cannot execute wsprd: $WSPRD" >&2
    echo "Set WSPRD=/path/to/wsprd and retry." >&2
    exit 1
fi
if [ ! -f "$WAV" ]; then
    echo "Input WAV not found: $WAV" >&2
    exit 1
fi

# Resolve paths before changing the working directory for older wsprd builds.
case "$WSPRD" in
    /*) ;;
    *) WSPRD="$(cd "$(dirname "$WSPRD")" && pwd)/$(basename "$WSPRD")" ;;
esac
case "$WAV" in
    /*) ;;
    *) WAV="$(cd "$(dirname "$WAV")" && pwd)/$(basename "$WAV")" ;;
esac
mkdir -p "$OUTDIR"
OUTDIR=$(cd "$OUTDIR" && pwd)

WAVNAME=$(basename "$WAV")
BASE=${WAVNAME%.*}
C2FILE="$OUTDIR/${BASE}-after-pass1.c2"
LOG="$OUTDIR/${BASE}-wsprd.log"
WORKDIR=$(mktemp -d "${TMPDIR:-/tmp}/wsprd-c2.XXXXXX")
trap 'rm -rf "$WORKDIR"' 0 1 2 15

# wsprd versions differ: newer builds accept a filename after -c; the
# classic WSJT-X build treats -c as a flag and writes 000000_0001.c2 in cwd.
USAGE=$("$WSPRD" 2>&1 || true)
if printf '%s\n' "$USAGE" | grep -Eq '^[[:space:]]*-c[[:space:]]+<file>'; then
    echo "Using wsprd -c <file> syntax."
    "$WSPRD" -c "$C2FILE" -wf 14.0956 "$WAV" >"$LOG" 2>&1 || {
        cat "$LOG" >&2
        exit 1
    }
else
    echo "Using classic wsprd -c flag syntax."
    (
        cd "$WORKDIR"
        "$WSPRD" -c -wf 14.0956 "$WAV"
    ) >"$LOG" 2>&1 || {
        cat "$LOG" >&2
        exit 1
    }
    if [ ! -f "$WORKDIR/000000_0001.c2" ]; then
        cat "$LOG" >&2
        echo "wsprd did not create the expected 000000_0001.c2 file." >&2
        echo "Check the wsprd usage output and log: $LOG" >&2
        exit 1
    fi
    mv "$WORKDIR/000000_0001.c2" "$C2FILE"
fi

if [ ! -s "$C2FILE" ]; then
    cat "$LOG" >&2
    echo "No non-empty C2 file was created: $C2FILE" >&2
    exit 1
fi

echo "Created: $C2FILE"
echo "Log:     $LOG"
echo "The C2 snapshot is the residual at the end of pass 1, after pass-1 decoded signals have been subtracted."
echo "Options used: -w -f 14.0956 (no -d, -q or -s)."
