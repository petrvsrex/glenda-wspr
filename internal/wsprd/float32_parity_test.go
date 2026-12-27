// SPDX-License-Identifier: GPL-3.0-or-later
package wsprd

import (
	"math"
	"testing"

	"github.com/petrvsrex/glenda-wspr/internal/wspr"
)

func TestFillToneOscillatorsUsesWSPRDFloatArithmetic(t *testing.T) {
	const (
		frequency = 12.345678901
		drift     = -1.23456789
		symbol    = 117
		tone      = 2
	)

	oscillators := make([]toneOscillator, wsprdSymbolCount*4)
	fillToneOscillators(oscillators, frequency, drift)
	got := oscillators[symbol*4+tone]

	// Independently follow the float variables and recurrence in
	// sync_and_demodulate(): f0/drift are rounded to float, fp is assigned
	// back to float, and each oscillator update is a float operation.
	f0, drift0 := float32(frequency), float32(drift)
	fp := float32(float64(f0) + (float64(drift0)/2.0)*(float64(symbol)-81.0)/81.0)
	pi := float32(math.Pi)
	dt := float32(1.0 / 375.0)
	df := float32(375.0 / 256.0)
	df05 := float32(float64(df) * 0.5)
	delta := float32(2)*pi*dt*(fp+df05)
	cdelta := float32(math.Cos(float64(delta)))
	sdelta := float32(math.Sin(float64(delta)))
	c, s := float32(1), float32(0)
	for sample := 0; sample < wsprdSymbolSamples; sample++ {
		if math.Float32bits(got.cos[sample]) != math.Float32bits(c) ||
			math.Float32bits(got.sin[sample]) != math.Float32bits(s) {
			t.Fatalf("oscillator sample %d differs from float32 recurrence", sample)
		}
		nextC := c*cdelta - s*sdelta
		nextS := c*sdelta + s*cdelta
		c, s = nextC, nextS
	}
	if math.Float32bits(got.endCos) != math.Float32bits(c) ||
		math.Float32bits(got.endSin) != math.Float32bits(s) {
		t.Fatal("end-of-symbol oscillator phase differs from float32 recurrence")
	}
}

func TestSyncScoreAtLagMatchesWSPRDFloat32Accumulation(t *testing.T) {
	channelSymbols, err := wspr.EncodeType1("K1ABC", "FN42", 37)
	if err != nil {
		t.Fatal(err)
	}
	baseband := makeSyntheticBaseband(channelSymbols, WSPR2BasebandSamples, 768, 13.137, -1.5, 0.1)
	const (
		lag       = 768
		frequency = 13.137
		drift     = -1.5
	)
	oscillators := make([]toneOscillator, wsprdSymbolCount*4)
	fillToneOscillators(oscillators, frequency, drift)

	got, err := syncScoreAtLag(baseband, lag, oscillators)
	if err != nil {
		t.Fatal(err)
	}
	want := referenceWSPRSyncScoreFloat32(baseband, lag, oscillators)
	if math.Float32bits(float32(got)) != math.Float32bits(want) {
		t.Fatalf("sync score %.9g, want float32 reference %.9g", got, want)
	}
}

func TestNoncoherentSequenceDetectionMatchesWSPRDFloat32Reference(t *testing.T) {
	channelSymbols, err := wspr.EncodeType1("K1ABC", "FN42", 37)
	if err != nil {
		t.Fatal(err)
	}
	baseband := makeSyntheticBaseband(channelSymbols, WSPR2BasebandSamples, 768, -13.18359375, -1.5, 0.1)
	sync := FineSync{
		StartSample:       768,
		FrequencyOffsetHz: -13.18359375,
		DriftHz:           -1.5,
		Sync:              1,
	}

	cases := []struct {
		blockSize int
		bitMetric bool
	}{
		{blockSize: 1},
		{blockSize: 2},
		{blockSize: 3},
		{blockSize: 6},
		{blockSize: 9},
		{blockSize: 1, bitMetric: true},
	}
	for _, tc := range cases {
		name := "block-" + itoa(tc.blockSize)
		if tc.bitMetric {
			name += "-bitmetric"
		}
		t.Run(name, func(t *testing.T) {
			options := NoncoherentOptions{BlockSize: tc.blockSize, SymbolFactor: 50, BitMetric: tc.bitMetric}
			got, err := NoncoherentSequenceDetection(baseband, sync, options)
			if err != nil {
				t.Fatal(err)
			}
			wantValues, wantRMS := referenceWSPRSoftSymbolsFloat32(baseband, sync, options)
			if got.Values != wantValues {
				for i := range got.Values {
					if got.Values[i] != wantValues[i] {
						t.Fatalf("soft symbol %d = %d, want float32 reference %d", i, got.Values[i], wantValues[i])
					}
				}
			}
			if math.Float64bits(got.RMS) != math.Float64bits(wantRMS) {
				t.Fatalf("RMS %.9g, want float32 reference %.9g", got.RMS, wantRMS)
			}
		})
	}
}

// referenceWSPRSyncScoreFloat32 is a direct float32 transcription of the
// correlator and sync-metric accumulation in wsprd's sync_and_demodulate().
func referenceWSPRSyncScoreFloat32(baseband []complex64, lag int, oscillators []toneOscillator) float32 {
	syncBits := wspr.SyncSequence()
	var signedEnergy, totalAmplitude float32
	for symbol := 0; symbol < wsprdSymbolCount; symbol++ {
		var powers [4]float32
		for tone := 0; tone < 4; tone++ {
			osc := oscillators[symbol*4+tone]
			var re, im float32
			for sample := 0; sample < wsprdSymbolSamples; sample++ {
				index := lag + symbol*wsprdSymbolSamples + sample
				if index <= 0 || index >= len(baseband) {
					continue
				}
				x := baseband[index]
				re += real(x)*osc.cos[sample] + imag(x)*osc.sin[sample]
				im += imag(x)*osc.cos[sample] - real(x)*osc.sin[sample]
			}
			powers[tone] = float32(math.Sqrt(float64(re*re + im*im)))
		}
		contrast := (powers[1] + powers[3]) - (powers[0] + powers[2])
		if syncBits[symbol] == 1 {
			signedEnergy += contrast
		} else {
			signedEnergy -= contrast
		}
		totalAmplitude += powers[0] + powers[1] + powers[2] + powers[3]
	}
	return signedEnergy / totalAmplitude
}

// referenceWSPRSoftSymbolsFloat32 follows the arrays and arithmetic types in
// noncoherent_sequence_detection() and the subsequent RMS check in wsprd.c.
func referenceWSPRSoftSymbolsFloat32(baseband []complex64, sync FineSync, options NoncoherentOptions) ([wsprdSymbolCount]uint8, float64) {
	var values [wsprdSymbolCount]uint8
	oscillators := make([]toneOscillator, wsprdSymbolCount*4)
	fillToneOscillators(oscillators, sync.FrequencyOffsetHz, sync.DriftHz)
	var responses [wsprdSymbolCount][4]toneResponse
	for symbol := 0; symbol < wsprdSymbolCount; symbol++ {
		for tone := 0; tone < 4; tone++ {
			osc := oscillators[symbol*4+tone]
			for sample := 0; sample < wsprdSymbolSamples; sample++ {
				index := sync.StartSample + symbol*wsprdSymbolSamples + sample
				if index <= 0 || index >= len(baseband) {
					continue
				}
				x := baseband[index]
				responses[symbol][tone].real += real(x)*osc.cos[sample] + imag(x)*osc.sin[sample]
				responses[symbol][tone].imag += imag(x)*osc.cos[sample] - real(x)*osc.sin[sample]
			}
		}
	}

	syncBits := wspr.SyncSequence()
	blockSize := options.BlockSize
	sequenceCount := 1 << blockSize
	sequencePowers := make([]float32, sequenceCount)
	var soft [wsprdSymbolCount]float32
	for blockStart := 0; blockStart < wsprdSymbolCount; blockStart += blockSize {
		for sequence := 0; sequence < sequenceCount; sequence++ {
			var xi, xq float32
			cm, sm := float32(1), float32(0)
			for offset := 0; offset < blockSize; offset++ {
				bit := (sequence >> (blockSize - 1 - offset)) & 1
				symbol := blockStart + offset
				tone := int(syncBits[symbol]) + 2*bit
				response := responses[symbol][tone]
				xi += response.real*cm + response.imag*sm
				xq += response.imag*cm - response.real*sm
				osc := oscillators[symbol*4+tone]
				cm, sm = osc.endCos*cm-osc.endSin*sm, osc.endSin*cm+osc.endCos*sm
			}
			sequencePowers[sequence] = float32(math.Sqrt(float64(xi*xi + xq*xq)))
		}
		for offset := 0; offset < blockSize; offset++ {
			mask := 1 << (blockSize - 1 - offset)
			var maxOne, maxZero float32
			for sequence, power := range sequencePowers {
				if sequence&mask != 0 {
					if power > maxOne {
						maxOne = power
					}
				} else if power > maxZero {
					maxZero = power
				}
			}
			metric := maxOne - maxZero
			if options.BitMetric {
				denominator := maxOne
				if maxZero > denominator {
					denominator = maxZero
				}
				if denominator > 0 {
					metric /= denominator
				}
			}
			soft[blockStart+offset] = metric
		}
	}

	var mean, meanSquare float32
	for _, metric := range soft {
		mean = float32(float64(mean) + float64(metric)/162.0)
		meanSquare = float32(float64(meanSquare) + float64(metric)*float64(metric)/162.0)
	}
	scale := float32(math.Sqrt(float64(meanSquare - mean*mean)))
	var sumSquares float32
	factor := float32(options.SymbolFactor)
	for i, metric := range soft {
		value := factor * (metric / scale)
		if value > 127 {
			value = 127
		} else if value < -128 {
			value = -128
		}
		values[i] = uint8(int(value + 128))
		quantizedSoft := int(values[i]) - 128
		sumSquares += float32(quantizedSoft * quantizedSoft)
	}
	rms := float32(math.Sqrt(float64(sumSquares) / 162.0))
	return values, float64(rms)
}
