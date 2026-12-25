package wspr

import (
	"fmt"
	"strings"
)

// PackType1 packs a standard callsign, a four-character Maidenhead locator,
// and a power level into the 50-bit WSPR Type 1 message.
//
// powerDBm may be any integer from 0 through 60. WSPR maps it to the nearest
// representable power level using the protocol's correction table.
func PackType1(callsign, locator string, powerDBm int) (uint64, error) {
	cs, err := normalizeCallsign(callsign)
	if err != nil {
		return 0, err
	}

	grid, err := normalizeLocator(locator)
	if err != nil {
		return 0, err
	}

	powerBits, err := packPower(powerDBm)
	if err != nil {
		return 0, err
	}

	// Callsign field: 28 bits. The six character positions have radices
	// 37, 36, 10, 27, 27, 27 respectively.
	callValues := make([]int, 6)
	for i := 0; i < len(cs); i++ {
		callValues[i] = strings.IndexByte(callAlphabet, cs[i])
		if callValues[i] < 0 {
			return 0, fmt.Errorf("invalid callsign character %q", cs[i])
		}
	}

	nCall := callValues[0]
	nCall = 36*nCall + callValues[1]
	nCall = 10*nCall + callValues[2]
	nCall = 27*nCall + (callValues[3] - 10)
	nCall = 27*nCall + (callValues[4] - 10)
	nCall = 27*nCall + (callValues[5] - 10)

	// Locator field: 15 bits.
	g0 := strings.IndexByte(gridAlphabet, grid[0])
	g1 := strings.IndexByte(gridAlphabet, grid[1])
	g2 := int(grid[2] - '0')
	g3 := int(grid[3] - '0')
	nGrid := (179-10*g0-g2)*180 + 10*g1 + g3

	word := (uint64(nCall) << 22) | (uint64(nGrid) << 7) | powerBits
	return word, nil
}

// EncodeType1 returns the 162 WSPR channel symbols (values 0..3) for a
// standard Type 1 message.
func EncodeType1(callsign, locator string, powerDBm int) ([]byte, error) {
	word, err := PackType1(callsign, locator, powerDBm)
	if err != nil {
		return nil, err
	}
	return EncodeWord(word), nil
}
