package wspr

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

type compoundCallsignKind uint8

const (
	compoundPrefix compoundCallsignKind = iota + 1
	compoundSuffix
	compoundNumericSuffix
)

type compoundCallsign struct {
	base      string // normalized six-character standard callsign
	kind      compoundCallsignKind
	extension string
}

// parseCompoundCallsign validates the subset of compound callsigns representable
// by WSPR Type 2. Type 2 supports a one-to-three-character prefix, a one-
// character alphanumeric suffix, or a numeric suffix from /10 through /99.
func parseCompoundCallsign(callsign string) (compoundCallsign, error) {
	call := strings.ToUpper(strings.TrimSpace(callsign))
	if strings.ContainsAny(call, " \t\r\n") {
		return compoundCallsign{}, errors.New("compound callsign must not contain whitespace")
	}
	if strings.Count(call, "/") != 1 {
		return compoundCallsign{}, errors.New("Type 2 requires exactly one slash in the callsign")
	}
	parts := strings.SplitN(call, "/", 2)
	left, right := parts[0], parts[1]
	if left == "" || right == "" {
		return compoundCallsign{}, errors.New("compound callsign must have text on both sides of the slash")
	}

	// First recognise a standard callsign followed by an add-on suffix.
	if base, err := normalizeCallsign(left); err == nil {
		if len(right) == 1 && isASCIIAlphaNumeric(right[0]) {
			return compoundCallsign{base: base, kind: compoundSuffix, extension: right}, nil
		}
		if len(right) == 2 && right[0] >= '0' && right[0] <= '9' && right[1] >= '0' && right[1] <= '9' {
			n, _ := strconv.Atoi(right)
			if n >= 10 {
				return compoundCallsign{base: base, kind: compoundNumericSuffix, extension: right}, nil
			}
		}
	}

	// Otherwise recognise a one-to-three-character prefix before a standard call.
	if len(left) >= 1 && len(left) <= 3 {
		validPrefix := true
		for i := 0; i < len(left); i++ {
			if !isASCIIAlphaNumeric(left[i]) {
				validPrefix = false
				break
			}
		}
		if validPrefix {
			if base, err := normalizeCallsign(right); err == nil {
				return compoundCallsign{base: base, kind: compoundPrefix, extension: left}, nil
			}
		}
	}

	return compoundCallsign{}, fmt.Errorf("%q is not representable as a WSPR Type 2 compound callsign", callsign)
}

// PackType2 packs a compound callsign and power level into a WSPR Type 2
// 50-bit message. Type 2 deliberately carries no Maidenhead locator.
func PackType2(callsign string, powerDBm int) (uint64, error) {
	compound, err := parseCompoundCallsign(callsign)
	if err != nil {
		return 0, err
	}

	nCall, err := packCallField(compound.base)
	if err != nil {
		return 0, err
	}
	power, err := EffectivePower(powerDBm)
	if err != nil {
		return 0, err
	}

	var ng int
	nadd := 0
	switch compound.kind {
	case compoundPrefix:
		// Prefixes are right-aligned in a three-character base-37 field.
		prefix := strings.Repeat(" ", 3-len(compound.extension)) + compound.extension
		for i := 0; i < len(prefix); i++ {
			ng = 37*ng + callsignCharacterValue(prefix[i])
		}
		if ng >= 32768 {
			ng -= 32768
			nadd = 1
		}
	case compoundSuffix:
		ng = 60000 - 32768 + callsignCharacterValue(compound.extension[0])
		nadd = 1
	case compoundNumericSuffix:
		n, _ := strconv.Atoi(compound.extension)
		ng = 60000 + 26 + n
		nadd = 1
	default:
		return 0, errors.New("unsupported Type 2 compound callsign form")
	}

	// The second 22-bit field carries the extension, power and Type 2 marker.
	n2 := uint64(128*ng + power + 1 + nadd + 64)
	word := (nCall << 22) | (n2 & ((1 << 22) - 1))
	return word, nil
}

// EncodeType2 returns the 162 WSPR channel symbols for a Type 2 message.
func EncodeType2(callsign string, powerDBm int) ([]byte, error) {
	word, err := PackType2(callsign, powerDBm)
	if err != nil {
		return nil, err
	}
	return EncodeWord(word), nil
}

func callsignCharacterValue(c byte) int {
	if c >= '0' && c <= '9' {
		return int(c - '0')
	}
	if c >= 'A' && c <= 'Z' {
		return int(c-'A') + 10
	}
	return 36 // space in the WSPR base-37 alphabet
}
