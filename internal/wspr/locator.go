package wspr

import (
	"errors"
	"strings"
)

const gridAlphabet = "ABCDEFGHIJKLMNOPQR"

// normalizeLocator validates and uppercases a four-character Maidenhead
// locator suitable for a WSPR Type 1 message.
func normalizeLocator(locator string) (string, error) {
	locator = strings.ToUpper(strings.TrimSpace(locator))
	if len(locator) != 4 {
		return "", errors.New("Type 1 locator must be a four-character Maidenhead locator")
	}
	if locator[0] < 'A' || locator[0] > 'R' || locator[1] < 'A' || locator[1] > 'R' {
		return "", errors.New("locator letters must be between A and R")
	}
	if locator[2] < '0' || locator[2] > '9' || locator[3] < '0' || locator[3] > '9' {
		return "", errors.New("locator positions 3 and 4 must be digits")
	}
	return locator, nil
}

// normalizeLocator6 validates a six-character Maidenhead locator, including
// the A-X subsquare letters used by WSPR Type 3.
func normalizeLocator6(locator string) (string, error) {
	locator = strings.ToUpper(strings.TrimSpace(locator))
	if len(locator) != 6 {
		return "", errors.New("Type 3 locator must be a six-character Maidenhead locator")
	}
	if locator[0] < 'A' || locator[0] > 'R' || locator[1] < 'A' || locator[1] > 'R' {
		return "", errors.New("locator field letters must be between A and R")
	}
	if locator[2] < '0' || locator[2] > '9' || locator[3] < '0' || locator[3] > '9' {
		return "", errors.New("locator square positions must be digits")
	}
	if locator[4] < 'A' || locator[4] > 'X' || locator[5] < 'A' || locator[5] > 'X' {
		return "", errors.New("locator subsquare letters must be between A and X")
	}
	return locator, nil
}
