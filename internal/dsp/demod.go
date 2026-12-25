// Package dsp contains small, dependency-free WSPR signal-processing routines.
package dsp

import (
	"errors"
	"fmt"
	"math"
)

// Demodulate4FSK performs symbol-synchronous, hard-decision demodulation of a
// four-tone FSK signal. It is the first receive-chain stage, not a complete
// WSPR decoder: callers must provide exactly symbol-aligned samples and the
// centre audio frequency. Timing/frequency search and message FEC decoding are
// intentionally implemented in later stages.
//
// samplesPerSymbol is the number of input samples in one symbol. The function
// returns one symbol value (0..3) and a confidence value (0..1) per symbol.
// Confidence is the winning tone's energy divided by the summed energy of all
// four tone correlators.
func Demodulate4FSK(samples []int16, sampleRate, samplesPerSymbol int, centerHz float64) ([]byte, []float64, error) {
	if sampleRate <= 0 {
		return nil, nil, errors.New("sample rate must be greater than zero")
	}
	if samplesPerSymbol <= 0 {
		return nil, nil, errors.New("samples per symbol must be greater than zero")
	}
	if math.IsNaN(centerHz) || math.IsInf(centerHz, 0) {
		return nil, nil, errors.New("centre frequency must be finite")
	}
	spacing := float64(sampleRate) / float64(samplesPerSymbol)
	lowest := centerHz - 1.5*spacing
	highest := centerHz + 1.5*spacing
	if lowest <= 0 || highest >= float64(sampleRate)/2 {
		return nil, nil, fmt.Errorf("four-tone set %.3f..%.3f Hz is outside the Nyquist range", lowest, highest)
	}
	if len(samples) == 0 || len(samples)%samplesPerSymbol != 0 {
		return nil, nil, errors.New("sample count must be a non-zero multiple of samples per symbol")
	}

	symbolCount := len(samples) / samplesPerSymbol
	symbols := make([]byte, symbolCount)
	confidence := make([]float64, symbolCount)
	var tonePower [4]float64
	var phaseCos [4]float64
	var phaseSin [4]float64
	var stepCos [4]float64
	var stepSin [4]float64

	for tone := 0; tone < 4; tone++ {
		frequency := centerHz + (float64(tone)-1.5)*spacing
		step := 2 * math.Pi * frequency / float64(sampleRate)
		stepCos[tone] = math.Cos(step)
		stepSin[tone] = math.Sin(step)
	}

	for symbolIndex := 0; symbolIndex < symbolCount; symbolIndex++ {
		for tone := 0; tone < 4; tone++ {
			phaseCos[tone] = 1
			phaseSin[tone] = 0
			tonePower[tone] = 0
		}
		start := symbolIndex * samplesPerSymbol
		// Correlate each symbol against the four candidate tones. The complex
		// magnitude is independent of the signal's phase at the symbol start.
		var inPhase [4]float64
		var quadrature [4]float64
		for sampleIndex := 0; sampleIndex < samplesPerSymbol; sampleIndex++ {
			x := float64(samples[start+sampleIndex])
			for tone := 0; tone < 4; tone++ {
				inPhase[tone] += x * phaseCos[tone]
				quadrature[tone] -= x * phaseSin[tone]
				nextCos := phaseCos[tone]*stepCos[tone] - phaseSin[tone]*stepSin[tone]
				nextSin := phaseSin[tone]*stepCos[tone] + phaseCos[tone]*stepSin[tone]
				phaseCos[tone], phaseSin[tone] = nextCos, nextSin
			}
		}

		bestTone := 0
		var totalPower float64
		for tone := 0; tone < 4; tone++ {
			tonePower[tone] = inPhase[tone]*inPhase[tone] + quadrature[tone]*quadrature[tone]
			totalPower += tonePower[tone]
			if tonePower[tone] > tonePower[bestTone] {
				bestTone = tone
			}
		}
		symbols[symbolIndex] = byte(bestTone)
		if totalPower > 0 {
			confidence[symbolIndex] = tonePower[bestTone] / totalPower
		}
	}

	return symbols, confidence, nil
}
