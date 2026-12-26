// SPDX-License-Identifier: GPL-3.0-or-later
package wsprd

import (
	"math"
	"math/cmplx"
	"testing"

	"github.com/petrvsrex/glenda-wspr/internal/wspr"
)

func TestMakeWSPRReferenceMatchesWSPRFloatArithmetic(t *testing.T) {
	channelSymbols := make([]byte, wsprdSubtractSymbols)
	for i := range channelSymbols {
		channelSymbols[i] = byte((i*3 + 1) % 4)
	}
	const frequency = 7.123456789
	const drift = -1.375

	got := makeWSPRReference(channelSymbols, frequency, drift)
	want := makeWSPRReferenceCFloat(channelSymbols, frequency, drift)
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("reference sample %d = %v, want C-float result %v", i, got[i], want[i])
		}
	}
}

func TestMakeSubtractionFilterMatchesWSPRFloatArithmetic(t *testing.T) {
	gotWeights, gotPartial := makeSubtractionFilter()
	wantWeights, wantPartial := makeSubtractionFilterCFloat()

	for i := range wantWeights {
		if gotWeights[i] != wantWeights[i] {
			t.Fatalf("filter weight %d = %.9g, want %.9g", i, gotWeights[i], wantWeights[i])
		}
		if gotPartial[i] != wantPartial[i] {
			t.Fatalf("partial sum %d = %.9g, want %.9g", i, gotPartial[i], wantPartial[i])
		}
	}
}

// These test-only helpers spell out the C float storage boundaries separately
// from the production helpers. They mirror the declarations and expressions
// in wsprd.c subtract_signal2().
func makeWSPRReferenceCFloat(channelSymbols []byte, frequency, drift float64) []complex64 {
	reference := make([]complex64, len(channelSymbols)*wsprdSubtractSymbolSamples)
	pi := float32(4 * math.Atan(1.0))
	dt := float32(1.0 / 375.0)
	df := float32(375.0 / 256.0)
	twopidt := float32(2.0 * float64(pi) * float64(dt))
	f0 := float32(frequency)
	drift0 := float32(drift)
	nsym := float32(len(channelSymbols))
	var phi float32

	for i, symbol := range channelSymbols {
		cs := float32(symbol)
		half := float64(nsym) / 2.0
		dphi := float32(float64(twopidt) * (
			float64(f0) +
				(float64(drift0)/2.0)*(float64(float32(i))-half)/half +
				(float64(cs)-1.5)*float64(df),
		))
		for j := 0; j < wsprdSubtractSymbolSamples; j++ {
			index := i*wsprdSubtractSymbolSamples + j
			reference[index] = complex(float32(math.Cos(float64(phi))), float32(math.Sin(float64(phi))))
			phi += dphi
		}
	}
	return reference
}

func makeSubtractionFilterCFloat() ([]float32, []float32) {
	weights := make([]float32, wsprdSubtractFilterSamples)
	partial := make([]float32, wsprdSubtractFilterSamples)
	pi := float32(4 * math.Atan(1.0))
	denominator := float32(wsprdSubtractFilterSamples - 1)
	var norm float32
	for i := range weights {
		angle := float32(pi * float32(i) / denominator)
		weights[i] = float32(math.Sin(float64(angle)))
		norm += weights[i]
	}
	for i := range weights {
		weights[i] = weights[i] / norm
	}
	for i := 1; i < len(weights); i++ {
		partial[i] = partial[i-1] + weights[i]
	}
	return weights, partial
}

func TestSubtractDecodedSignalRemovesAllWSPRMessageTypes(t *testing.T) {
	cases := []struct {
		name string
		word uint64
	}{}
	word1, err := wspr.PackType1("K1ABC", "FN42", 37)
	if err != nil {
		t.Fatal(err)
	}
	word2, err := wspr.PackType2("PJ4/K1ABC", 27)
	if err != nil {
		t.Fatal(err)
	}
	word3, err := wspr.PackType3("K1ABC/QRP", "FN42AX", 23)
	if err != nil {
		t.Fatal(err)
	}
	cases = append(cases,
		struct {
			name string
			word uint64
		}{"type1", word1},
		struct {
			name string
			word uint64
		}{"type2", word2},
		struct {
			name string
			word uint64
		}{"type3", word3},
	)

	const (
		n       = WSPR2BasebandSamples
		start   = 768
		carrier = 7.32421875
		drift   = 2.0
		ampl    = 0.1
	)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			channelSymbols := wspr.EncodeWord(tc.word)
			baseband := make([]complex64, n)
			addSyntheticWSPR(baseband, channelSymbols, start, carrier, drift, ampl)

			sync := FineSync{StartSample: start, FrequencyOffsetHz: carrier, DriftHz: drift, Sync: 1}
			stats, err := SubtractDecodedSignal(baseband, sync, tc.word)
			if err != nil {
				t.Fatalf("SubtractDecodedSignal: %v", err)
			}
			if stats.MessageType < 1 || stats.MessageType > 3 {
				t.Errorf("message type %d, want 1..3", stats.MessageType)
			}
			if stats.SamplesModified != wsprdSubtractSignalSamples {
				t.Errorf("modified %d samples, want %d", stats.SamplesModified, wsprdSubtractSignalSamples)
			}
			if stats.ResidualToInputRatio >= 0.01 {
				t.Errorf("residual/input energy ratio %.6f, want < 0.01", stats.ResidualToInputRatio)
			}
			if stats.EstimatedSignalEnergy <= 0 {
				t.Error("estimated signal energy must be positive")
			}
		})
	}
}

func TestSubtractDecodedSignalPreservesOtherFrequency(t *testing.T) {
	targetWord, err := wspr.PackType1("K1ABC", "FN42", 37)
	if err != nil {
		t.Fatal(err)
	}
	otherWord, err := wspr.PackType1("W9XYZ", "EM10", 23)
	if err != nil {
		t.Fatal(err)
	}
	targetSymbols := wspr.EncodeWord(targetWord)
	otherSymbols := wspr.EncodeWord(otherWord)

	const (
		n           = WSPR2BasebandSamples
		start       = 640
		targetFreq  = 11.35
		targetDrift = 1.5
		targetAmp   = 0.10
		otherFreq   = -37.25
		otherDrift  = -1.0
		otherAmp    = 0.04
	)
	baseband := make([]complex64, n)
	addSyntheticWSPR(baseband, targetSymbols, start, targetFreq, targetDrift, targetAmp)
	addSyntheticWSPR(baseband, otherSymbols, start, otherFreq, otherDrift, otherAmp)

	beforeTarget := matchedAmplitude(baseband, targetSymbols, start, targetFreq, targetDrift)
	beforeOther := matchedAmplitude(baseband, otherSymbols, start, otherFreq, otherDrift)
	_, err = SubtractDecodedSignal(baseband, FineSync{
		StartSample: start, FrequencyOffsetHz: targetFreq, DriftHz: targetDrift, Sync: 1,
	}, targetWord)
	if err != nil {
		t.Fatalf("SubtractDecodedSignal: %v", err)
	}
	afterTarget := matchedAmplitude(baseband, targetSymbols, start, targetFreq, targetDrift)
	afterOther := matchedAmplitude(baseband, otherSymbols, start, otherFreq, otherDrift)

	if afterTarget >= beforeTarget*0.10 {
		t.Errorf("target amplitude %.6f after subtraction, before %.6f; want <10%%", afterTarget, beforeTarget)
	}
	if math.Abs(afterOther-beforeOther) > beforeOther*0.05 {
		t.Errorf("other signal amplitude changed from %.6f to %.6f; want within 5%%", beforeOther, afterOther)
	}
}

func TestSubtractDecodedSignalHandlesPartialRecordingEdges(t *testing.T) {
	word, err := wspr.PackType1("K1ABC", "FN42", 37)
	if err != nil {
		t.Fatal(err)
	}
	const (
		start   = -128
		carrier = -4.25
		drift   = -2.0
	)
	baseband := make([]complex64, WSPR2BasebandSamples)
	addSyntheticWSPR(baseband, wspr.EncodeWord(word), start, carrier, drift, 0.1)

	stats, err := SubtractDecodedSignal(baseband, FineSync{
		StartSample: start, FrequencyOffsetHz: carrier, DriftHz: drift,
	}, word)
	if err != nil {
		t.Fatalf("SubtractDecodedSignal: %v", err)
	}
	want := wsprdSubtractSignalSamples + start - 1 // sample zero is excluded, as in wsprd
	if stats.SamplesModified != want {
		t.Errorf("modified %d samples, want %d", stats.SamplesModified, want)
	}
	if stats.ResidualToInputRatio >= 0.02 {
		t.Errorf("partial-frame residual/input ratio %.6f, want < 0.02", stats.ResidualToInputRatio)
	}
}

func TestSubtractDecodedSignalRejectsInvalidInputWithoutMutation(t *testing.T) {
	baseband := make([]complex64, WSPR2BasebandSamples)
	baseband[100] = complex(0.25, -0.5)
	original := append([]complex64(nil), baseband...)

	_, err := SubtractDecodedSignal(baseband, FineSync{StartSample: 0}, uint64(1)<<wspr.MessageBits)
	if err == nil {
		t.Fatal("expected invalid payload error")
	}
	for i := range baseband {
		if baseband[i] != original[i] {
			t.Fatalf("baseband sample %d changed on invalid payload", i)
		}
	}

	_, err = SubtractDecodedSignal(baseband, FineSync{StartSample: 0}, 0)
	if err == nil {
		t.Fatal("expected invalid WSPR payload error")
	}
	for i := range baseband {
		if baseband[i] != original[i] {
			t.Fatalf("baseband sample %d changed on invalid decoded payload", i)
		}
	}
}

func addSyntheticWSPR(dst []complex64, symbols []byte, start int, frequency, drift, amplitude float64) {
	const twoPi = 2 * math.Pi
	var phase float64
	for symbol, channelSymbol := range symbols {
		carrier := frequency + (drift/2.0)*(float64(symbol)-81.0)/81.0
		toneFrequency := carrier + (float64(channelSymbol)-1.5)*(375.0/256.0)
		delta := twoPi * toneFrequency / 375.0
		for sample := 0; sample < 256; sample++ {
			index := start + symbol*256 + sample
			if index >= 0 && index < len(dst) {
				dst[index] += complex(float32(amplitude*math.Cos(phase)), float32(amplitude*math.Sin(phase)))
			}
			phase += delta
		}
	}
}

func matchedAmplitude(samples []complex64, symbols []byte, start int, frequency, drift float64) float64 {
	reference := make([]complex128, wsprdSubtractSignalSamples)
	const twoPi = 2 * math.Pi
	var phase float64
	for symbol, channelSymbol := range symbols {
		carrier := frequency + (drift/2.0)*(float64(symbol)-81.0)/81.0
		toneFrequency := carrier + (float64(channelSymbol)-1.5)*(375.0/256.0)
		delta := twoPi * toneFrequency / 375.0
		for sample := 0; sample < 256; sample++ {
			index := symbol*256 + sample
			reference[index] = cmplx.Rect(1, phase)
			phase += delta
		}
	}
	var sum complex128
	var count int
	for i, ref := range reference {
		index := start + i
		if index <= 0 || index >= len(samples) {
			continue
		}
		x := complex128(samples[index])
		sum += x * cmplx.Conj(ref)
		count++
	}
	if count == 0 {
		return 0
	}
	return cmplx.Abs(sum) / float64(count)
}
