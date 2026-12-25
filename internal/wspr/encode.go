// Package wspr implements the WSPR Type 1 message encoder.
//
// The package intentionally uses only the Go standard library so it can be
// built for Plan 9/9front and the usual Unix-like targets without CGO.
package wspr

import (
	"errors"
	"fmt"
	"strings"
)

const (
	MessageBits  = 50
	SymbolCount  = 162
	ConstraintK  = 32
	PowerMinDBm  = 0
	PowerMaxDBm  = 60
	callAlphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ "
	gridAlphabet = "ABCDEFGHIJKLMNOPQR"
)

// syncVector is the WSPR synchronisation sequence. Each entry is the LSB of
// the corresponding 2-bit channel symbol; the encoded data bit is the MSB.
var syncVector = [SymbolCount]byte{
	1, 1, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 1, 1, 1, 0,
	0, 0, 1, 0, 0, 1, 0, 1, 1, 1, 1, 0, 0, 0, 0, 0,
	0, 0, 1, 0, 0, 1, 0, 1, 0, 0, 0, 0, 0, 0, 1, 0,
	1, 1, 0, 0, 1, 1, 0, 1, 0, 0, 0, 1, 1, 0, 1, 0,
	0, 0, 0, 1, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 0, 1,
	0, 0, 1, 0, 1, 1, 0, 0, 0, 1, 1, 0, 1, 0, 1, 0,
	0, 0, 1, 0, 0, 0, 0, 0, 1, 0, 0, 1, 0, 0, 1, 1,
	1, 0, 1, 1, 0, 0, 1, 1, 0, 1, 0, 0, 0, 1, 1, 1,
	0, 0, 0, 0, 0, 1, 0, 1, 0, 0, 1, 1, 0, 0, 0, 0,
	0, 0, 0, 1, 1, 0, 1, 0, 1, 0, 0, 0, 0, 1, 1, 0,
	0, 0,
}

var powerCorrection = [10]int{0, -1, 1, 0, -1, 2, 1, 0, -1, 1}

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

	if powerDBm < PowerMinDBm || powerDBm > PowerMaxDBm {
		return 0, fmt.Errorf("power must be between %d and %d dBm", PowerMinDBm, PowerMaxDBm)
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

	// Power field: seven bits. The correction maps arbitrary integer dBm
	// input to one of the WSPR-representable levels.
	nPower := powerDBm + powerCorrection[powerDBm%10] + 64

	word := (uint64(nCall) << 22) | (uint64(nGrid) << 7) | uint64(nPower)
	return word, nil
}

// EffectivePower returns the power level that the WSPR decoder will report
// after applying the protocol's representable-level correction.
func EffectivePower(powerDBm int) (int, error) {
	if powerDBm < PowerMinDBm || powerDBm > PowerMaxDBm {
		return 0, fmt.Errorf("power must be between %d and %d dBm", PowerMinDBm, PowerMaxDBm)
	}
	return powerDBm + powerCorrection[powerDBm%10], nil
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

// EncodeWord applies the WSPR rate-1/2, K=32 convolutional code, bit
// interleaver, and sync vector to a 50-bit message word.
func EncodeWord(word uint64) []byte {
	// The word is processed MSB first, followed by 31 zero tail bits.
	// The shift registers are 32-bit wide; overflow is intentional.
	var reg0, reg1 uint32
	coded := make([]byte, 0, SymbolCount)
	for i := 0; i < MessageBits+ConstraintK-1; i++ {
		var bit uint32
		if i < MessageBits {
			bit = uint32((word >> uint(MessageBits-1-i)) & 1)
		}
		reg0 = (reg0 << 1) | bit
		reg1 = (reg1 << 1) | bit
		coded = append(coded,
			parity32(reg0&0xF2D05351),
			parity32(reg1&0xE4613C47),
		)
	}

	interleaved := interleave(coded)
	symbols := make([]byte, SymbolCount)
	for i := 0; i < SymbolCount; i++ {
		symbols[i] = syncVector[i] | (interleaved[i] << 1)
	}
	return symbols
}

func normalizeCallsign(callsign string) (string, error) {
	callsign = strings.ToUpper(strings.TrimSpace(callsign))

	if strings.ContainsRune(callsign, '/') {
		return "", errors.New("compound callsigns require WSPR Type 2; only Type 1 is supported")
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

func parity32(v uint32) byte {
	var parity byte
	for v != 0 {
		parity ^= byte(v & 1)
		v >>= 1
	}
	return parity
}

func reverseByte(v byte) byte {
	var out byte
	for i := 0; i < 8; i++ {
		out = (out << 1) | (v & 1)
		v >>= 1
	}
	return out
}

func interleave(in []byte) []byte {
	out := make([]byte, SymbolCount)
	source := 0
	for i := 0; i < 256; i++ {
		destination := int(reverseByte(byte(i)))
		if destination < SymbolCount {
			out[destination] = in[source]
			source++
		}
	}
	return out
}
