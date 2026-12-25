package wspr

import (
	"errors"
	"fmt"
	"strings"
)

const callAlphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ "

// normalizeCallsign validates and pads a standard WSPR Type 1 callsign to
// its six-character packed representation.
func normalizeCallsign(callsign string) (string, error) {
	callsign = strings.ToUpper(strings.TrimSpace(callsign))

	if strings.ContainsRune(callsign, '/') {
		return "", errors.New("compound callsigns are not valid in a Type 1 message; select Type 2 or Type 3")
	}
	if len(callsign) < 3 || len(callsign) > 6 {
		return "", errors.New("Type 1 callsign must contain 3 to 6 characters before padding")
	}

	// Validate the supplied text before applying the Type 1 padding rules.
	// Callsigns are ASCII in the WSPR Type 1 character set.
	for i := 0; i < len(callsign); i++ {
		c := callsign[i]
		if !((c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')) {
			return "", fmt.Errorf("invalid callsign character %q", c)
		}
	}

	// WSPR Type 1 stores the digit in character position three. Callsigns
	// with a one-character prefix (for example K1ABC) are left-padded.
	if callsign[2] < '0' || callsign[2] > '9' {
		if callsign[1] < '0' || callsign[1] > '9' {
			return "", errors.New("Type 1 callsign requires a digit in position 2 or 3")
		}
		callsign = " " + callsign
	}
	if len(callsign) > 6 {
		return "", errors.New("callsign does not fit the Type 1 six-character field")
	}
	callsign += strings.Repeat(" ", 6-len(callsign))

	// Character 1 may be a letter or digit (or the leading pad space).
	// Character 2 must be alphanumeric; character 3 must be a digit.
	if callsign[0] != ' ' && !isASCIIAlphaNumeric(callsign[0]) {
		return "", errors.New("Type 1 callsign position 1 must be alphanumeric or a leading space")
	}
	if !isASCIIAlphaNumeric(callsign[1]) {
		return "", errors.New("Type 1 callsign position 2 must be alphanumeric")
	}
	if callsign[2] < '0' || callsign[2] > '9' {
		return "", errors.New("Type 1 callsign position 3 must be a digit")
	}

	// The final three positions contain one to three letters, followed only
	// by optional right-padding spaces. Digits and embedded spaces are not
	// representable in the Type 1 suffix field.
	suffixLetters := 0
	paddingStarted := false
	for i := 3; i < 6; i++ {
		c := callsign[i]
		if c == ' ' {
			paddingStarted = true
			continue
		}
		if c < 'A' || c > 'Z' {
			return "", errors.New("Type 1 callsign positions 4-6 must contain letters followed by optional spaces")
		}
		if paddingStarted {
			return "", errors.New("Type 1 callsign suffix cannot contain letters after padding spaces")
		}
		suffixLetters++
	}
	if suffixLetters == 0 {
		return "", errors.New("Type 1 callsign must contain at least one suffix letter")
	}

	return callsign, nil
}

func isASCIIAlphaNumeric(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// packCallField converts a normalized six-character callsign field into the
// 28-bit mixed-radix WSPR callsign value. The input must already have been
// checked and padded by normalizeCallsign.
func packCallField(normalized string) (uint64, error) {
	if len(normalized) != 6 {
		return 0, fmt.Errorf("packed callsign field must be six characters")
	}
	values := [6]int{}
	for i := 0; i < len(normalized); i++ {
		values[i] = strings.IndexByte(callAlphabet, normalized[i])
		if values[i] < 0 {
			return 0, fmt.Errorf("invalid callsign field character %q", normalized[i])
		}
	}

	n := values[0]
	n = 36*n + values[1]
	n = 10*n + values[2]
	n = 27*n + (values[3] - 10)
	n = 27*n + (values[4] - 10)
	n = 27*n + (values[5] - 10)
	return uint64(n), nil
}
