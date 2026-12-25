// SPDX-License-Identifier: GPL-3.0-or-later
package wsprd

import (
	"math"
	"testing"

	"github.com/petrvsrex/glenda-wspr/internal/wspr"
)

func TestFindCoarseSyncOnEncodedWSPRWaveform(t *testing.T) {
	symbols, err := wspr.EncodeType1("K1ABC", "FN42", 37)
	if err != nil {
		t.Fatal(err)
	}
	const (
		n       = 46080
		start   = 768
		carrier = 7.32421875
		drift   = 2.0
	)
	samples := make([]complex64, n)
	phase := 0.0
	for i := 0; i < n; i++ {
		f := 0.0
		if i >= start {
			si := (i - start) / 256
			if si < len(symbols) {
				f = carrier + (float64(symbols[si])-1.5)*(375.0/256.0) + (drift/2.0)*(float64(si)-81.0)/81.0
			}
		}
		phase += 2 * math.Pi * f / 375.0
		samples[i] = complex(float32(0.1*math.Cos(phase)), float32(0.1*math.Sin(phase)))
	}
	spec, err := ComputePowerSpectrogram(samples)
	if err != nil {
		t.Fatal(err)
	}
	cand := Candidate{FrequencyOffsetHz: carrier}
	got, err := FindCoarseSync(spec, []Candidate{cand}, DefaultCoarseSyncOptions())
	if err != nil {
		t.Fatal(err)
	}
	result := got[0]
	if result.StartOffsetSamples != start {
		t.Errorf("start offset %d samples, want %d", result.StartOffsetSamples, start)
	}
	if result.DriftHz != int(drift) {
		t.Errorf("drift %d Hz, want %d Hz", result.DriftHz, int(drift))
	}
	if math.Abs(result.FrequencyOffsetHz-carrier) > wsprdBasebandBinHz+1e-9 {
		t.Errorf("coarse frequency %.6f Hz differs from %.6f Hz by more than one bin", result.FrequencyOffsetHz, carrier)
	}
	if result.Sync < 0.3 {
		t.Errorf("coarse sync %.4f, want at least 0.3", result.Sync)
	}
	if result.ValidSymbols != wsprdSyncSymbols {
		t.Errorf("valid symbols %d, want %d", result.ValidSymbols, wsprdSyncSymbols)
	}
}
