// SPDX-License-Identifier: GPL-3.0-or-later
package wsprd

import (
	"math"
	"testing"

	"github.com/petrvsrex/glenda-wspr/internal/wspr"
)

func TestDefaultFineSyncOptionsUsesEightSampleTimingStep(t *testing.T) {
	fine := DefaultFineSyncOptions()

	if got, want := fine.FineTimeSearchRadiusSamples, 32; got != want {
		t.Fatalf("fine timing radius %d, want %d", got, want)
	}
	if got, want := fine.FineTimeSearchStepSamples, 8; got != want {
		t.Fatalf("fine timing step %d, want %d", got, want)
	}

	decoder := DefaultDecoderOptions()
	if got, want := decoder.Fine.FineTimeSearchStepSamples, 8; got != want {
		t.Fatalf("decoder fine timing step %d, want %d", got, want)
	}
}

func TestFindFineSyncRefinesTimingFrequencyAndDrift(t *testing.T) {
	symbols, err := wspr.EncodeType1("K1ABC", "FN42", 37)
	if err != nil {
		t.Fatal(err)
	}
	const (
		start   = 768
		carrier = 7.32421875
		drift   = 2.5
	)
	baseband := makeSyntheticBaseband(symbols, 46080, start, carrier, drift, 0.1)
	spectrogram, err := ComputePowerSpectrogram(baseband)
	if err != nil {
		t.Fatal(err)
	}
	coarseCandidates, err := FindCoarseSync(spectrogram, []Candidate{{FrequencyOffsetHz: carrier}}, DefaultCoarseSyncOptions())
	if err != nil {
		t.Fatal(err)
	}
	coarse := coarseCandidates[0]

	got, err := FindFineSync(baseband, coarse, DefaultFineSyncOptions())
	if err != nil {
		t.Fatal(err)
	}
	if got.StartSample != start {
		t.Errorf("start sample %d, want %d (coarse was %d)", got.StartSample, start, coarse.StartOffsetSamples)
	}
	if math.Abs(got.FrequencyOffsetHz-carrier) > 0.126 {
		t.Errorf("frequency %.6f Hz, want %.6f Hz within half a search step", got.FrequencyOffsetHz, carrier)
	}
	if math.Abs(got.DriftHz-drift) > 0.26 {
		t.Errorf("drift %.3f Hz, want %.3f Hz within half a search step", got.DriftHz, drift)
	}
	if got.Sync < 0.9 {
		t.Errorf("fine sync %.4f, want >= 0.9", got.Sync)
	}
	if !got.FineSearchApplied {
		t.Error("expected the fine timing/frequency grid to run for a strong signal")
	}
}

func TestNoncoherentSequenceDetectionDecodesEncodedWaveform(t *testing.T) {
	const (
		start   = 768
		carrier = -13.18359375
		drift   = -1.5
	)
	wantWord, err := wspr.PackType1("K1ABC", "FN42", 37)
	if err != nil {
		t.Fatal(err)
	}
	channelSymbols, err := wspr.EncodeType1("K1ABC", "FN42", 37)
	if err != nil {
		t.Fatal(err)
	}
	baseband := makeSyntheticBaseband(channelSymbols, 46080, start, carrier, drift, 0.1)
	fine := FineSync{
		StartSample:       start,
		FrequencyOffsetHz: carrier,
		DriftHz:           drift,
		Sync:              1,
	}

	for _, blockSize := range []int{1, 2, 3, 6, 9} {
		t.Run("block-"+itoa(blockSize), func(t *testing.T) {
			got, err := NoncoherentSequenceDetection(baseband, fine, NoncoherentOptions{
				BlockSize:    blockSize,
				SymbolFactor: 50,
			})
			if err != nil {
				t.Fatal(err)
			}
			if got.BlockSize != blockSize || got.RMS <= 0 {
				t.Fatalf("unexpected result metadata: block=%d RMS=%f", got.BlockSize, got.RMS)
			}
			if got.RMS < 40.625 {
				t.Errorf("RMS %.2f below wsprd's default minrms threshold 40.625", got.RMS)
			}
			var quantizedSquares float64
			for _, value := range got.Values {
				softValue := int(value) - 128
				quantizedSquares += float64(softValue * softValue)
			}
			wantRMS := float64(float32(math.Sqrt(quantizedSquares / wsprdSymbolCount)))
			if math.Abs(got.RMS-wantRMS) > 1e-12 {
				t.Errorf("RMS %.12f does not match quantized symbol RMS %.12f", got.RMS, wantRMS)
			}

			interleavedLLR := got.FanoLLR()
			deinterleaved, err := wspr.DeinterleaveSoft(interleavedLLR[:])
			if err != nil {
				t.Fatal(err)
			}
			word, _, err := wspr.FanoDecodeSoft(deinterleaved, 0)
			if err != nil {
				t.Fatalf("Fano decode failed: %v", err)
			}
			if word != wantWord {
				t.Errorf("decoded payload %#013x, want %#013x", word, wantWord)
			}
		})
	}
}

func TestFindFineSyncHonorsUpstreamFineSearchThreshold(t *testing.T) {
	symbols, err := wspr.EncodeType1("K1ABC", "FN42", 37)
	if err != nil {
		t.Fatal(err)
	}
	baseband := makeSyntheticBaseband(symbols, 46080, 768, 2.0, 0, 0.1)
	coarse := CoarseSync{
		StartOffsetSamples: 768,
		FrequencyOffsetHz:  2.0,
		DriftHz:            0,
		Sync:               0.2,
	}
	options := DefaultFineSyncOptions()
	options.MinSyncForFineSearch = 1.0
	got, err := FindFineSync(baseband, coarse, options)
	if err != nil {
		t.Fatal(err)
	}
	if got.FineSearchApplied {
		t.Fatal("fine search should be skipped when sync is below the configured threshold")
	}
}

func TestNoncoherentSequenceDetectionRejectsBadBlockSize(t *testing.T) {
	baseband := make([]complex64, 46080)
	_, err := NoncoherentSequenceDetection(baseband, FineSync{}, NoncoherentOptions{BlockSize: 4, SymbolFactor: 50})
	if err == nil {
		t.Fatal("expected unsupported block-size error")
	}
}

func TestFindFineSyncValidatesInputs(t *testing.T) {
	coarse := CoarseSync{FrequencyOffsetHz: 1}
	if _, err := FindFineSync(nil, coarse, DefaultFineSyncOptions()); err == nil {
		t.Fatal("expected empty-baseband error")
	}
	invalidTime := DefaultFineSyncOptions()
	invalidTime.CoarseTimeSearchStepSamples = 0
	if _, err := FindFineSync(make([]complex64, 100), coarse, invalidTime); err == nil {
		t.Fatal("expected invalid time-step error")
	}
	invalidFrequency := DefaultFineSyncOptions()
	invalidFrequency.CoarseFrequencySearchRangeHz = 1
	invalidFrequency.CoarseFrequencySearchStepHz = 0.3
	if _, err := FindFineSync(make([]complex64, 100), coarse, invalidFrequency); err == nil {
		t.Fatal("expected non-divisible frequency-grid error")
	}
}

func makeSyntheticBaseband(symbols []byte, sampleCount, start int, carrier, drift, amplitude float64) []complex64 {
	baseband := make([]complex64, sampleCount)
	phase := 0.0
	for sample := 0; sample < sampleCount; sample++ {
		frequency := 0.0
		if sample >= start {
			symbol := (sample - start) / wsprdSymbolSamples
			if symbol < len(symbols) {
				frequency = carrier + (float64(symbols[symbol])-1.5)*wsprdToneSpacingHz +
					(drift/2.0)*(float64(symbol)-81.0)/81.0
			}
		}
		phase += 2 * math.Pi * frequency / WSPR2BasebandSampleRate
		baseband[sample] = complex(float32(amplitude*math.Cos(phase)), float32(amplitude*math.Sin(phase)))
	}
	return baseband
}

func itoa(value int) string {
	const digits = "0123456789"
	if value == 0 {
		return "0"
	}
	var buf [20]byte
	index := len(buf)
	for value > 0 {
		index--
		buf[index] = digits[value%10]
		value /= 10
	}
	return string(buf[index:])
}
