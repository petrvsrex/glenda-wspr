package wspr

import (
	"errors"
	"fmt"
	"math"
)

const (
	fanoInputBits        = MessageBits + ConstraintK - 1
	fanoTailBits         = ConstraintK - 1
	fanoMetricScale      = 16.0
	fanoMetricClamp      = 8.0
	fanoThresholdStep    = 16
	defaultFanoMaxCycles = 5000 * fanoInputBits
)

// FanoMetricPerInputBit normalizes the cumulative Fano path metric by the
// number of convolutional input trellis steps (50 payload bits + 31 tail bits).
// It is useful for comparing candidates decoded with the same LLR scaling, but
// it is not a probability or a standalone validity threshold.
func FanoMetricPerInputBit(metric int) float64 {
	return float64(metric) / float64(fanoInputBits)
}

// FanoDecodeSoft decodes the 162 deinterleaved convolutional-code bit LLRs
// into the original 50-bit WSPR payload. Positive LLR values favour zero;
// negative values favour one. The final 31 encoder tail bits are constrained
// to zero as required by the WSPR K=32, rate-1/2 code.
//
// maxCycles limits sequential-decoder work. Pass zero to use the default
// budget. The returned metric is the cumulative integer path metric.
func FanoDecodeSoft(codeBitLLR []float64, maxCycles int) (uint64, int, error) {
	if len(codeBitLLR) != SymbolCount {
		return 0, 0, fmt.Errorf("got %d soft code bits, want %d", len(codeBitLLR), SymbolCount)
	}
	for i, value := range codeBitLLR {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return 0, 0, fmt.Errorf("soft code bit %d is not finite", i)
		}
	}
	if maxCycles <= 0 {
		maxCycles = defaultFanoMaxCycles
	}

	nodes := make([]fanoNode, fanoInputBits)
	nodes[0] = newFanoNode(0, 0, 0, codeBitLLR)
	threshold := 0
	position := 0
	tailStart := fanoInputBits - fanoTailBits

	for cycle := 0; cycle < maxCycles; cycle++ {
		node := &nodes[position]
		nextMetric := node.gamma + node.branchMetric[node.choice]
		if nextMetric >= threshold {
			if node.gamma < threshold+fanoThresholdStep {
				for nextMetric >= threshold+fanoThresholdStep {
					threshold += fanoThresholdStep
				}
			}
			node.chosenBit = byte(node.state & 1)
			if position == fanoInputBits-1 {
				var word uint64
				for i := 0; i < MessageBits; i++ {
					word = (word << 1) | uint64(nodes[i].chosenBit)
				}
				return word, nextMetric, nil
			}

			previousState := node.state << 1
			position++
			nodes[position] = newFanoNode(position, previousState, nextMetric, codeBitLLR)
			continue
		}

		// The current branch violates the Fano threshold. Backtrack to the
		// nearest node that can try its second-best branch, or lower the
		// threshold when no such node is currently reachable.
		for {
			if position == 0 || nodes[position-1].gamma < threshold {
				threshold -= fanoThresholdStep
				if node.choice != 0 {
					node.choice = 0
					node.state ^= 1
				}
				break
			}

			position--
			node = &nodes[position]
			if position < tailStart && node.choice != 1 {
				node.choice = 1
				node.state ^= 1
				break
			}
		}
	}

	return 0, 0, fmt.Errorf("Fano decoder timed out after %d cycles at input bit %d", maxCycles, position)
}

type fanoNode struct {
	state        uint32
	gamma        int
	branchMetric [2]int // best branch first, second-best branch second
	choice       int
	chosenBit    byte
}

func newFanoNode(position int, previousState uint32, gamma int, llr []float64) fanoNode {
	state0 := previousState
	state1 := previousState | 1
	metric0 := branchMetric(state0, position, llr)

	// The last 31 input bits are the known zero tail. No alternate branch is
	// allowed in this section of the trellis.
	if position >= fanoInputBits-fanoTailBits {
		return fanoNode{
			state:        state0,
			gamma:        gamma,
			branchMetric: [2]int{metric0, math.MinInt / 4},
			choice:       0,
		}
	}

	metric1 := branchMetric(state1, position, llr)
	if metric1 > metric0 {
		return fanoNode{
			state:        state1,
			gamma:        gamma,
			branchMetric: [2]int{metric1, metric0},
			choice:       0,
		}
	}
	return fanoNode{
		state:        state0,
		gamma:        gamma,
		branchMetric: [2]int{metric0, metric1},
		choice:       0,
	}
}

func branchMetric(state uint32, position int, llr []float64) int {
	out0 := parity32(state & 0xF2D05351)
	out1 := parity32(state & 0xE4613C47)
	m0 := softBitMetric(llr[2*position], out0)
	m1 := softBitMetric(llr[2*position+1], out1)
	return m0 + m1
}

func softBitMetric(llr float64, bit byte) int {
	if llr > fanoMetricClamp {
		llr = fanoMetricClamp
	} else if llr < -fanoMetricClamp {
		llr = -fanoMetricClamp
	}
	if bit != 0 {
		llr = -llr
	}
	return int(math.Round(llr * fanoMetricScale))
}

// UnpackWord reconstructs a user-visible Type 1, Type 2 or Type 3 message
// from a decoded 50-bit WSPR payload. A Type 3 message carries only a
// callsign hash; Callsign is therefore left empty and CallHash15 is populated.
func UnpackWord(word uint64) (DecodedMessage, error) {
	if word >= (uint64(1) << MessageBits) {
		return DecodedMessage{}, errors.New("WSPR payload exceeds 50 bits")
	}
	nCall := (word >> 22) & ((1 << 28) - 1)
	n2 := word & ((1 << 22) - 1)
	ntype := int(n2&0x7f) - 64
	call, err := unpackCallField(nCall)
	if err != nil {
		return DecodedMessage{}, err
	}

	if ntype < 0 {
		power := -(ntype + 1)
		if !isRepresentablePower(power) {
			return DecodedMessage{}, fmt.Errorf("invalid Type 3 power field %d", power)
		}
		rotatedGrid := stringsTrimSpaces(call)
		if len(rotatedGrid) != 6 {
			return DecodedMessage{}, fmt.Errorf("invalid Type 3 locator field %q", rotatedGrid)
		}
		grid := rotatedGrid[5:] + rotatedGrid[:5]
		if _, err := normalizeLocator6(grid); err != nil {
			return DecodedMessage{}, fmt.Errorf("invalid Type 3 locator: %w", err)
		}
		return DecodedMessage{
			Type:       3,
			Locator:    grid,
			PowerDBm:   power,
			CallHash15: uint16((n2 >> 7) & 0x7fff),
		}, nil
	}

	if ntype > 62 {
		return DecodedMessage{}, fmt.Errorf("invalid WSPR message type marker %d", ntype)
	}
	if isRepresentablePower(ntype) {
		if _, err := normalizeCallsign(call); err != nil {
			return DecodedMessage{}, fmt.Errorf("invalid Type 1 callsign: %w", err)
		}
		gridNumber := int(n2 >> 7)
		grid, err := unpackGrid4(gridNumber)
		if err != nil {
			return DecodedMessage{}, err
		}
		if call == "" {
			return DecodedMessage{}, errors.New("empty Type 1 callsign")
		}
		return DecodedMessage{Type: 1, Callsign: call, Locator: grid, PowerDBm: ntype}, nil
	}

	// Type 2 uses otherwise-unused low-seven-bit power markers to carry an
	// extension selector. This is the inverse of the WSPR Type 2 packing rule.
	nu := ntype % 10
	nadd := nu
	if nu > 3 {
		nadd = nu - 3
	}
	if nu > 7 {
		nadd = nu - 7
	}
	power := ntype - nadd
	if !isRepresentablePower(power) {
		return DecodedMessage{}, fmt.Errorf("invalid Type 2 power field %d", power)
	}
	extensionValue := int(n2>>7) + 32768*(nadd-1)
	compound, err := unpackType2Extension(extensionValue, call)
	if err != nil {
		return DecodedMessage{}, err
	}
	return DecodedMessage{Type: 2, Callsign: compound, PowerDBm: power}, nil
}

// DecodedMessage is a decoded WSPR payload. For Type 3, Callsign is empty
// because the protocol transmits a 15-bit hash rather than the callsign text.
type DecodedMessage struct {
	Type       int
	Callsign   string
	Locator    string
	PowerDBm   int
	CallHash15 uint16
}

func isRepresentablePower(power int) bool {
	if power < PowerMinDBm || power > PowerMaxDBm {
		return false
	}
	last := power % 10
	return last == 0 || last == 3 || last == 7
}

func unpackCallField(value uint64) (string, error) {
	values := [6]int{}
	v := value
	values[5] = int(v%27) + 10
	v /= 27
	values[4] = int(v%27) + 10
	v /= 27
	values[3] = int(v%27) + 10
	v /= 27
	values[2] = int(v % 10)
	v /= 10
	values[1] = int(v % 36)
	v /= 36
	values[0] = int(v)
	if values[0] < 0 || values[0] >= len(callAlphabet) ||
		values[1] < 0 || values[1] >= len(callAlphabet) ||
		values[2] < 0 || values[2] > 9 {
		return "", errors.New("invalid WSPR callsign field")
	}
	var b [6]byte
	for i := range values {
		if values[i] < 0 || values[i] >= len(callAlphabet) {
			return "", errors.New("invalid WSPR callsign character value")
		}
		b[i] = callAlphabet[values[i]]
	}
	return stringsTrimSpaces(string(b[:])), nil
}

func unpackGrid4(value int) (string, error) {
	if value < 0 || value >= 180*180 {
		return "", fmt.Errorf("invalid Type 1 grid field %d", value)
	}
	q := value / 180
	r := value % 180
	x := 179 - q
	if x < 0 || x >= 180 {
		return "", fmt.Errorf("invalid Type 1 grid field %d", value)
	}
	g0, g2 := x/10, x%10
	g1, g3 := r/10, r%10
	grid := string([]byte{'A' + byte(g0), 'A' + byte(g1), '0' + byte(g2), '0' + byte(g3)})
	if _, err := normalizeLocator(grid); err != nil {
		return "", fmt.Errorf("invalid Type 1 grid: %w", err)
	}
	return grid, nil
}

func unpackType2Extension(value int, base string) (string, error) {
	if _, err := normalizeCallsign(base); err != nil {
		return "", fmt.Errorf("invalid Type 2 base callsign: %w", err)
	}
	if value < 0 {
		return "", errors.New("negative Type 2 extension field")
	}
	if value < 60000 {
		var prefix [3]byte
		v := value
		for i := 2; i >= 0; i-- {
			digit := v % 37
			v /= 37
			if digit == 36 {
				prefix[i] = ' '
			} else if digit < 10 {
				prefix[i] = byte('0' + digit)
			} else if digit < 36 {
				prefix[i] = byte('A' + digit - 10)
			} else {
				return "", errors.New("invalid Type 2 prefix character")
			}
		}
		p := stringsTrimSpaces(string(prefix[:]))
		if p == "" {
			return "", errors.New("empty Type 2 prefix")
		}
		return p + "/" + base, nil
	}

	suffix := value - 60000
	if suffix >= 0 && suffix <= 35 {
		var c byte
		if suffix < 10 {
			c = byte('0' + suffix)
		} else {
			c = byte('A' + suffix - 10)
		}
		return base + "/" + string(c), nil
	}
	if suffix >= 36 && suffix <= 125 {
		number := suffix - 26
		return fmt.Sprintf("%s/%02d", base, number), nil
	}
	return "", fmt.Errorf("invalid Type 2 extension field %d", value)
}

func stringsTrimSpaces(value string) string {
	start, end := 0, len(value)
	for start < end && value[start] == ' ' {
		start++
	}
	for end > start && value[end-1] == ' ' {
		end--
	}
	return value[start:end]
}
