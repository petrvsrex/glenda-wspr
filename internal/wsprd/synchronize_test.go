// SPDX-License-Identifier: GPL-3.0-or-later
package wsprd

import (
	"math"
	"testing"

	"github.com/petrvsrex/glenda-wspr/internal/wspr"
)

func TestFindCoarseSyncFindsFrequencyTimeAndDrift(t *testing.T) {
	const (
		frames      = 359
		timeBin     = 5
		initialBin  = 260
		actualBin   = 262
		actualDrift = 2
	)
	spectrogram := syntheticSyncSpectrogram(frames, timeBin, actualBin, actualDrift)
	candidate := Candidate{
		Bin:               209, // initial FFT bin 260: 209 + 51
		FrequencyOffsetHz: float64(initialBin-256) * wsprdBasebandBinHz,
		SignalToNoiseDB:   -5,
		RelativePower:     100,
	}

	got, err := FindCoarseSync(spectrogram, []Candidate{candidate}, DefaultCoarseSyncOptions())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d coarse results, want 1", len(got))
	}
	result := got[0]
	if result.FrequencyOffsetHz != float64(actualBin-256)*wsprdBasebandBinHz {
		t.Errorf("frequency offset %.9f Hz, want %.9f Hz", result.FrequencyOffsetHz, float64(actualBin-256)*wsprdBasebandBinHz)
	}
	if result.StartOffsetSamples != 128*(timeBin+1) {
		t.Errorf("start offset %d samples, want %d", result.StartOffsetSamples, 128*(timeBin+1))
	}
	wantTimeOffset := float64(128*(timeBin+1))/WSPR2BasebandSampleRate - 2
	if math.Abs(result.TimeOffsetSeconds-wantTimeOffset) > 1e-12 {
		t.Errorf("time offset %.9f s, want %.9f s", result.TimeOffsetSeconds, wantTimeOffset)
	}
	if result.DriftHz != actualDrift {
		t.Errorf("drift %d Hz, want %d Hz", result.DriftHz, actualDrift)
	}
	if result.Sync < 0.95 {
		t.Errorf("sync score %.4f, want at least 0.95", result.Sync)
	}
	if result.ValidSymbols != wsprdSyncSymbols {
		t.Errorf("valid symbols %d, want %d", result.ValidSymbols, wsprdSyncSymbols)
	}
}

func TestFindCoarseSyncHandlesPartialSignalAtBeginning(t *testing.T) {
	const (
		frames       = 359
		timeBin      = -10
		frequencyBin = 264
		drift        = -3
	)
	spectrogram := syntheticSyncSpectrogram(frames, timeBin, frequencyBin, drift)
	candidate := Candidate{
		FrequencyOffsetHz: float64(frequencyBin-256) * wsprdBasebandBinHz,
	}

	got, err := FindCoarseSync(spectrogram, []Candidate{candidate}, DefaultCoarseSyncOptions())
	if err != nil {
		t.Fatal(err)
	}
	if got[0].StartOffsetSamples != 128*(timeBin+1) {
		t.Errorf("start offset %d, want %d", got[0].StartOffsetSamples, 128*(timeBin+1))
	}
	if got[0].DriftHz != drift {
		t.Errorf("drift %d Hz, want %d Hz", got[0].DriftHz, drift)
	}
	if got[0].ValidSymbols >= wsprdSyncSymbols || got[0].ValidSymbols < wsprdSyncSymbols-6 {
		t.Errorf("valid symbols %d, want a partial count near %d", got[0].ValidSymbols, wsprdSyncSymbols-5)
	}
}

func TestFindCoarseSyncValidatesInputs(t *testing.T) {
	if _, err := FindCoarseSync(PowerSpectrogram{}, nil, DefaultCoarseSyncOptions()); err == nil {
		t.Fatal("expected invalid spectrogram error")
	}

	spectrogram := PowerSpectrogram{frames: 1, power: make([]float32, wsprdSpectrumFFTSize)}
	if _, err := FindCoarseSync(spectrogram, nil, CoarseSyncOptions{MaxDriftHz: -1}); err == nil {
		t.Fatal("expected negative drift error")
	}
	if _, err := FindCoarseSync(spectrogram, nil, CoarseSyncOptions{MaxDriftHz: 21}); err == nil {
		t.Fatal("expected excessive drift error")
	}
	if _, err := FindCoarseSync(spectrogram, []Candidate{{FrequencyOffsetHz: math.NaN()}}, DefaultCoarseSyncOptions()); err == nil {
		t.Fatal("expected non-finite candidate frequency error")
	}

	if _, err := FindCoarseSync(spectrogram, []Candidate{{FrequencyOffsetHz: 200}}, DefaultCoarseSyncOptions()); err == nil {
		t.Fatal("expected out-of-band candidate frequency error")
	}

	if got, err := FindCoarseSync(spectrogram, nil, DefaultCoarseSyncOptions()); err != nil || len(got) != 0 {
		t.Fatalf("empty candidate list: got %d results, err %v", len(got), err)
	}
}

func TestWSPRSyncVectorHas162Bits(t *testing.T) {
	if len(wspr.SyncSequence()) != wsprdSyncSymbols {
		t.Fatalf("sync vector length %d, want %d", len(wspr.SyncSequence()), wsprdSyncSymbols)
	}
}

func syntheticSyncSpectrogram(frames, timeBin, frequencyBin, drift int) PowerSpectrogram {
	spectrogram := PowerSpectrogram{
		frames: frames,
		power:  make([]float32, wsprdSpectrumFFTSize*frames),
	}
	for i := range spectrogram.power {
		spectrogram.power[i] = 1
	}

	// A strong tone in the sync-selected pair creates a high metric at the
	// requested time/frequency/drift hypothesis and noise elsewhere.
	syncBits := wspr.SyncSequence()
	for symbol, syncBit := range syncBits {
		frame := timeBin + 2*symbol
		if frame < 0 || frame >= frames {
			continue
		}
		driftOffset := ((float64(symbol) - 81.0) / 81.0) * float64(drift) / (2.0 * wsprdBasebandBinHz)
		center := int(float64(frequencyBin) + driftOffset)
		// Alternate data bits so the test distinguishes the correct carrier
		// bin from the two-tone ambiguity of an all-zero data pattern.
		dataBit := symbol % 2
		tone := int(syncBit) + 2*dataBit
		strongBin := center + 2*tone - 3
		if strongBin >= 0 && strongBin < wsprdSpectrumFFTSize {
			spectrogram.power[strongBin*frames+frame] = 10000
		}
	}
	return spectrogram
}
