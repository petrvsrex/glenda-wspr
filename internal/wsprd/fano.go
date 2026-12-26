// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright 1994 Phil Karn, KA9Q.
// Go port of the Fano decoder used by WSJT-X; upstream notes minor modifications
// by Joe Taylor, K1JT.
package wsprd

import (
	"errors"
	"fmt"
	"math"

	"github.com/petrvsrex/glenda-wspr/internal/wspr"
)

const (
	wsprdFanoInputBits       = 81 // 50 payload bits followed by 31 zero tail bits
	wsprdFanoTailBits        = 31
	wsprdFanoThresholdDelta  = 60
	wsprdFanoMetricBias      = 0.45
	wsprdFanoMaxCyclesPerBit = 10000
	wsprdFanoDefaultMinRMS   = 52.0 * (50.0 / 64.0)
	wsprdFanoPoly1           = uint32(0xf2d05351)
	wsprdFanoPoly2           = uint32(0xe4613c47)
)

var (
	ErrFanoTimeout        = errors.New("wsprd Fano decoder timed out")
	ErrFanoRMSBelowLimit  = errors.New("soft-symbol RMS is below wsprd's acceptance threshold")
	ErrInvalidWSPRPayload = errors.New("Fano decoded an invalid WSPR payload")
)

// FanoOptions controls the WSPR Fano sequential decoder. Zero-valued fields
// select the upstream defaults; use DefaultFanoOptions when overriding only
// selected fields. MinRMS is applied by DecodeDemodulated; set it to a negative
// value to disable that pre-decode check. DecodeSoftSymbols does not apply an
// RMS threshold because it receives only the byte metrics.
type FanoOptions struct {
	MetricBias      float64 `json:"metric_bias"`
	ThresholdStep   int     `json:"threshold_step"`
	MaxCyclesPerBit uint32  `json:"max_cycles_per_bit"`
	MinRMS          float64 `json:"min_rms"`
}

// DefaultFanoOptions returns the parameters used by current wsprd for WSPR-2:
// bias=0.45, threshold delta=60, maxcycles=10000 per trellis input bit, and
// minrms=52*(50/64) for the default symbol normalization factor of 50.
func DefaultFanoOptions() FanoOptions {
	return FanoOptions{
		MetricBias:      wsprdFanoMetricBias,
		ThresholdStep:   wsprdFanoThresholdDelta,
		MaxCyclesPerBit: wsprdFanoMaxCyclesPerBit,
		MinRMS:          wsprdFanoDefaultMinRMS,
	}
}

// FanoResult contains the decoded WSPR payload and the principal diagnostics
// returned by wsprd's fano() routine.
type FanoResult struct {
	PayloadWord uint64              `json:"payload_word"`
	Message     wspr.DecodedMessage `json:"message"`
	Metric      int                 `json:"metric"`
	Cycles      uint32              `json:"cycles"`
	MaxProgress int                 `json:"max_progress"`
	RMS         float64             `json:"rms"`
	DecodedData [10]byte            `json:"decoded_data"`
}

// DecodeDemodulated applies wsprd's default RMS gate and then runs its
// soft-decision Fano decoder on the interleaved byte metrics from
// NoncoherentSequenceDetection. The function performs WSPR deinterleaving,
// FEC decoding, and Type 1/2/3 payload validation.
func DecodeDemodulated(symbols DemodulatedSymbols, options FanoOptions) (FanoResult, error) {
	options, err := normalizeFanoOptions(options)
	if err != nil {
		return FanoResult{}, err
	}
	if !finite(symbols.RMS) || symbols.RMS < 0 {
		return FanoResult{}, errors.New("soft-symbol RMS is not finite and non-negative")
	}
	if options.MinRMS >= 0 && symbols.RMS <= options.MinRMS {
		return FanoResult{RMS: symbols.RMS}, fmt.Errorf("%w: got %.3f, require > %.3f", ErrFanoRMSBelowLimit, symbols.RMS, options.MinRMS)
	}
	result, err := DecodeSoftSymbols(symbols.Values[:], options)
	result.RMS = symbols.RMS
	return result, err
}

// DecodeSoftSymbols accepts the 162 interleaved wsprd-style soft bytes (0..255,
// neutral at 128), deinterleaves them, performs the K=32 rate-1/2 Fano search,
// and validates the resulting 50-bit payload as a WSPR Type 1, 2, or 3 message.
//
// This is a Go port of Phil Karn's Fano decoder as used by WSJT-X lib/wsprd,
// including the Layland-Lushbaugh convolutional polynomials, branch metric
// table, threshold backtracking, zero-tail constraint, and cycle budget.
func DecodeSoftSymbols(interleaved []uint8, options FanoOptions) (FanoResult, error) {
	options, err := normalizeFanoOptions(options)
	if err != nil {
		return FanoResult{}, err
	}
	if len(interleaved) != wsprdSymbolCount {
		return FanoResult{}, fmt.Errorf("got %d soft symbols, want %d", len(interleaved), wsprdSymbolCount)
	}

	deinterleaved := deinterleaveBytes(interleaved)
	metricTable := buildFanoMetricTable(options.MetricBias)
	decoded, metric, cycles, progress, err := runWSPRDFano(
		deinterleaved,
		metricTable,
		options.ThresholdStep,
		options.MaxCyclesPerBit,
	)
	result := FanoResult{
		Metric:      metric,
		Cycles:      cycles,
		MaxProgress: progress,
		DecodedData: decoded,
	}
	if err != nil {
		return result, err
	}

	word := payloadWordFromBytes(decoded[:])
	message, err := wspr.UnpackWord(word)
	result.PayloadWord = word
	if err != nil {
		// wsprd stops the current block/jitter search as soon as Fano succeeds;
		// its later unpk_ sanity checks decide whether the message is printable.
		// Keep that distinction so an invalid payload is not mistaken for a
		// failed Fano attempt that should try another timing offset.
		return result, fmt.Errorf("%w: %v", ErrInvalidWSPRPayload, err)
	}
	result.Message = message
	return result, nil
}

func normalizeFanoOptions(options FanoOptions) (FanoOptions, error) {
	defaults := DefaultFanoOptions()
	if options == (FanoOptions{}) {
		return defaults, nil
	}
	if options.MetricBias == 0 {
		options.MetricBias = defaults.MetricBias
	}
	if options.ThresholdStep == 0 {
		options.ThresholdStep = defaults.ThresholdStep
	}
	if options.MaxCyclesPerBit == 0 {
		options.MaxCyclesPerBit = defaults.MaxCyclesPerBit
	}
	if options.MinRMS == 0 {
		options.MinRMS = defaults.MinRMS
	}
	if !finite(options.MetricBias) || options.MetricBias < -5 || options.MetricBias > 5 {
		return FanoOptions{}, errors.New("Fano metric bias must be finite and between -5 and 5")
	}
	if options.ThresholdStep <= 0 || options.ThresholdStep > 100000 {
		return FanoOptions{}, errors.New("Fano threshold step must be between 1 and 100000")
	}
	if options.MaxCyclesPerBit > (math.MaxUint32-2)/wsprdFanoInputBits {
		return FanoOptions{}, errors.New("Fano cycle budget is too large")
	}
	if math.IsNaN(options.MinRMS) || math.IsInf(options.MinRMS, 0) {
		return FanoOptions{}, errors.New("Fano minimum RMS must be finite")
	}
	return options, nil
}

type fanoMetricTable [2][256]int

func buildFanoMetricTable(bias float64) fanoMetricTable {
	var table fanoMetricTable
	for i, value := range wsprdSixDBMetricTable {
		table[0][i] = int(math.Round(10 * (value - bias)))
		table[1][i] = int(math.Round(10 * (wsprdSixDBMetricTable[255-i] - bias)))
	}
	return table
}

type wsprdFanoNode struct {
	encState uint32
	gamma    int
	metrics  [4]int
	branch   [2]int // best branch first, second-best branch second
	choice   int
}

func runWSPRDFano(symbols []uint8, table fanoMetricTable, delta int, maxCyclesPerBit uint32) ([10]byte, int, uint32, int, error) {
	var decoded [10]byte
	if len(symbols) != wsprdSymbolCount {
		return decoded, 0, 0, 0, errors.New("invalid deinterleaved WSPR symbol count")
	}
	if delta <= 0 || maxCyclesPerBit == 0 || maxCyclesPerBit > (math.MaxUint32-2)/wsprdFanoInputBits {
		return decoded, 0, 0, 0, errors.New("invalid Fano decoder limits")
	}

	// The C implementation allocates nbits+1 nodes so that the terminal node
	// can hold the final cumulative metric after the last branch is accepted.
	nodes := make([]wsprdFanoNode, wsprdFanoInputBits+1)
	for i := 0; i < wsprdFanoInputBits; i++ {
		a, b := int(symbols[2*i]), int(symbols[2*i+1])
		nodes[i].metrics = [4]int{
			table[0][a] + table[0][b],
			table[0][a] + table[1][b],
			table[1][a] + table[0][b],
			table[1][a] + table[1][b],
		}
	}

	lastNode := wsprdFanoInputBits - 1
	tailNode := wsprdFanoInputBits - wsprdFanoTailBits
	position := 0
	lsym := encodeWSPRDFanoSymbol(nodes[position].encState)
	m0 := nodes[position].metrics[lsym]
	m1 := nodes[position].metrics[3^lsym]
	if m0 > m1 {
		nodes[position].branch = [2]int{m0, m1}
	} else {
		nodes[position].branch = [2]int{m1, m0}
		nodes[position].encState++
	}
	nodes[position].choice = 0

	threshold := 0
	maxProgress := 0
	maxCycles := maxCyclesPerBit * wsprdFanoInputBits
	var cycle uint32
	for cycle = 1; cycle <= maxCycles; cycle++ {
		if position > maxProgress {
			maxProgress = position
		}
		node := &nodes[position]
		nextMetric := node.gamma + node.branch[node.choice]
		if nextMetric >= threshold {
			if node.gamma < threshold+delta {
				for nextMetric >= threshold+delta {
					threshold += delta
				}
			}
			nodes[position+1].gamma = nextMetric
			nodes[position+1].encState = node.encState << 1
			position++
			if position == lastNode+1 {
				break
			}

			lsym = encodeWSPRDFanoSymbol(nodes[position].encState)
			if position >= tailNode {
				// The final 31 input bits are known zeros.
				nodes[position].branch[0] = nodes[position].metrics[lsym]
			} else {
				m0 = nodes[position].metrics[lsym]
				m1 = nodes[position].metrics[3^lsym]
				if m0 > m1 {
					nodes[position].branch = [2]int{m0, m1}
				} else {
					nodes[position].branch = [2]int{m1, m0}
					nodes[position].encState++
				}
			}
			nodes[position].choice = 0
			continue
		}

		// The threshold was violated. Follow wsprd's backtracking rules:
		// first try the alternate branch before the zero tail; otherwise
		// relax the threshold when no earlier node can be revisited.
		for {
			if position == 0 || nodes[position-1].gamma < threshold {
				threshold -= delta
				if nodes[position].choice != 0 {
					nodes[position].choice = 0
					nodes[position].encState ^= 1
				}
				break
			}
			position--
			if position < tailNode && nodes[position].choice != 1 {
				nodes[position].choice++
				nodes[position].encState ^= 1
				break
			}
		}
	}

	if position != lastNode+1 {
		// Upstream reports i+1 after the loop's final failed iteration. The
		// budget is bounded above so this value cannot wrap uint32.
		timeoutCycles := maxCycles + 2
		return decoded, nodes[position].gamma, timeoutCycles, maxProgress,
			fmt.Errorf("%w after %d iterations at trellis depth %d", ErrFanoTimeout, maxCycles, position)
	}

	// The upstream fano() extracts one byte from the path state every eight
	// trellis steps. nbits>>3 is ten bytes for WSPR's 81 input bits.
	for i := 0; i < len(decoded); i++ {
		decoded[i] = byte(nodes[7+8*i].encState)
	}
	return decoded, nodes[wsprdFanoInputBits].gamma, cycle + 1, maxProgress, nil
}

func encodeWSPRDFanoSymbol(state uint32) int {
	return int(parity32(state&wsprdFanoPoly1)<<1 | parity32(state&wsprdFanoPoly2))
}

func parity32(value uint32) byte {
	var parity byte
	for value != 0 {
		parity ^= byte(value & 1)
		value >>= 1
	}
	return parity
}

func deinterleaveBytes(interleaved []uint8) []uint8 {
	out := make([]uint8, wsprdSymbolCount)
	destination := 0
	for i := 0; i < 256; i++ {
		index := int(reverseByte(uint8(i)))
		if index < wsprdSymbolCount {
			out[destination] = interleaved[index]
			destination++
		}
	}
	return out
}

func reverseByte(value uint8) uint8 {
	var result uint8
	for i := 0; i < 8; i++ {
		result = (result << 1) | (value & 1)
		value >>= 1
	}
	return result
}

func payloadWordFromBytes(data []byte) uint64 {
	var word uint64
	for bit := 0; bit < wspr.MessageBits; bit++ {
		word <<= 1
		word |= uint64((data[bit/8] >> uint(7-bit%8)) & 1)
	}
	return word
}
