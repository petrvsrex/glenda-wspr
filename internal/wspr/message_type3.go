package wspr

import (
	"fmt"
	"strings"
)

// PackType3 packs a callsign hash, six-character Maidenhead locator, and
// power level into a WSPR Type 3 50-bit message.
func PackType3(callsign, locator string, powerDBm int) (uint64, error) {
	call, err := normalizeType3Callsign(callsign)
	if err != nil {
		return 0, err
	}
	grid, err := normalizeLocator6(locator)
	if err != nil {
		return 0, err
	}
	power, err := EffectivePower(powerDBm)
	if err != nil {
		return 0, err
	}

	// A six-character locator is rotated to fit the ordinary six-character
	// callsign packing field: FK52UD becomes K52UDF.
	gridCall, err := normalizeCallsign(grid[1:] + grid[:1])
	if err != nil {
		return 0, fmt.Errorf("encode Type 3 locator: %w", err)
	}
	nGrid, err := packCallField(gridCall)
	if err != nil {
		return 0, err
	}

	hash := uint64(callsignHash15(call))
	// Type 3 uses a negative power marker in the low seven bits.
	n2 := (hash << 7) + uint64(63-power)
	word := (nGrid << 22) | (n2 & ((1 << 22) - 1))
	return word, nil
}

// EncodeType3 returns the 162 WSPR channel symbols for a Type 3 message.
func EncodeType3(callsign, locator string, powerDBm int) ([]byte, error) {
	word, err := PackType3(callsign, locator, powerDBm)
	if err != nil {
		return nil, err
	}
	return EncodeWord(word), nil
}

func normalizeType3Callsign(callsign string) (string, error) {
	call := strings.ToUpper(strings.TrimSpace(callsign))
	if len(call) < 3 || len(call) > 12 {
		return "", fmt.Errorf("Type 3 callsign must contain 3 to 12 characters")
	}
	if strings.ContainsAny(call, " \t\r\n") || strings.Count(call, "/") > 1 || strings.HasPrefix(call, "/") || strings.HasSuffix(call, "/") {
		return "", fmt.Errorf("invalid Type 3 callsign %q", callsign)
	}
	for i := 0; i < len(call); i++ {
		c := call[i]
		if !isASCIIAlphaNumeric(c) && c != '/' {
			return "", fmt.Errorf("invalid character %q in Type 3 callsign", c)
		}
	}
	return call, nil
}
