package dsp

import (
	"errors"
	"fmt"
	"math"
)

// Demodulate4FSKSoft produces one data-bit log-likelihood ratio (LLR) per
// WSPR channel symbol. Positive values favour data bit 0; negative values
// favour data bit 1. syncBits supplies the known least-significant sync bit
// for each channel symbol, so only the two compatible FSK tones are compared.
//
// The returned LLRs remain in transmitted/interleaved order. The caller must
// use wspr.DeinterleaveSoft before convolutional decoding.
func Demodulate4FSKSoft(samples []int16, sampleRate, samplesPerSymbol int, centerHz float64, syncBits [162]byte) ([]float64, []byte, []float64, error) {
	powers, err := fourTonePowers(samples, sampleRate, samplesPerSymbol, centerHz)
	if err != nil {
		return nil, nil, nil, err
	}
	llr := make([]float64, len(powers))
	symbols := make([]byte, len(powers))
	confidence := make([]float64, len(powers))
	for i, tonePower := range powers {
		sync := syncBits[i] & 1
		powerZero := tonePower[int(sync)]
		powerOne := tonePower[int(sync)+2]
		floor := (powerZero + powerOne) * 1e-12
		if floor < 1e-12 {
			floor = 1e-12
		}
		value := 0.5 * math.Log((powerZero+floor)/(powerOne+floor))
		if value > 8 {
			value = 8
		} else if value < -8 {
			value = -8
		}
		llr[i] = value
		dataBit := byte(0)
		if value < 0 {
			dataBit = 1
		}
		symbols[i] = (dataBit << 1) | sync
		total := powerZero + powerOne
		if total > 0 {
			if powerZero > powerOne {
				confidence[i] = powerZero / total
			} else {
				confidence[i] = powerOne / total
			}
		}
	}
	return llr, symbols, confidence, nil
}

func fourTonePowers(samples []int16, sampleRate, samplesPerSymbol int, centerHz float64) ([][4]float64, error) {
	if sampleRate <= 0 {
		return nil, errors.New("sample rate must be greater than zero")
	}
	if samplesPerSymbol <= 0 {
		return nil, errors.New("samples per symbol must be greater than zero")
	}
	if math.IsNaN(centerHz) || math.IsInf(centerHz, 0) {
		return nil, errors.New("centre frequency must be finite")
	}
	spacing := float64(sampleRate) / float64(samplesPerSymbol)
	lowest := centerHz - 1.5*spacing
	highest := centerHz + 1.5*spacing
	if lowest <= 0 || highest >= float64(sampleRate)/2 {
		return nil, fmt.Errorf("four-tone set %.3f..%.3f Hz is outside the Nyquist range", lowest, highest)
	}
	if len(samples) == 0 || len(samples)%samplesPerSymbol != 0 {
		return nil, errors.New("sample count must be a non-zero multiple of samples per symbol")
	}

	var stepCos, stepSin [4]float64
	for tone := 0; tone < 4; tone++ {
		frequency := centerHz + (float64(tone)-1.5)*spacing
		phaseStep := 2 * math.Pi * frequency / float64(sampleRate)
		stepCos[tone] = math.Cos(phaseStep)
		stepSin[tone] = math.Sin(phaseStep)
	}

	result := make([][4]float64, len(samples)/samplesPerSymbol)
	for symbolIndex := range result {
		var phaseCos, phaseSin [4]float64
		var inPhase, quadrature [4]float64
		for tone := 0; tone < 4; tone++ {
			phaseCos[tone] = 1
		}
		start := symbolIndex * samplesPerSymbol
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
		for tone := 0; tone < 4; tone++ {
			result[symbolIndex][tone] = inPhase[tone]*inPhase[tone] + quadrature[tone]*quadrature[tone]
		}
	}
	return result, nil
}
