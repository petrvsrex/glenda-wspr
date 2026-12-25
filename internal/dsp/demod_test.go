package dsp

import (
	"math"
	"testing"
)

func TestDemodulate4FSKAlignedSymbols(t *testing.T) {
	const (
		sampleRate       = 12000
		samplesPerSymbol = 8192
		centerHz         = 1500.0
	)
	want := make([]byte, 162)
	for i := range want {
		want[i] = byte((i*3 + i/7) & 3)
	}

	samples := synthesizeSymbols(want, sampleRate, samplesPerSymbol, centerHz)
	got, confidence, err := Demodulate4FSK(samples, sampleRate, samplesPerSymbol, centerHz)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Fatalf("got %d symbols, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("symbol %d = %d, want %d", i, got[i], want[i])
		}
		if confidence[i] < 0.90 || confidence[i] > 1.0 {
			t.Errorf("symbol %d confidence = %.4f, want >= 0.90", i, confidence[i])
		}
	}
}

func TestDemodulate4FSKRejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name             string
		samples          []int16
		sampleRate       int
		samplesPerSymbol int
		centerHz         float64
	}{
		{"empty", nil, 12000, 8192, 1500},
		{"partial symbol", []int16{1}, 12000, 8192, 1500},
		{"zero sample rate", []int16{1, 2}, 0, 1, 1500},
		{"zero symbol size", []int16{1, 2}, 12000, 0, 1500},
		{"NaN centre", []int16{1, 2}, 12000, 1, math.NaN()},
		{"above Nyquist", []int16{1, 2}, 12000, 1, 6000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := Demodulate4FSK(tc.samples, tc.sampleRate, tc.samplesPerSymbol, tc.centerHz); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func synthesizeSymbols(symbols []byte, sampleRate, samplesPerSymbol int, centerHz float64) []int16 {
	out := make([]int16, len(symbols)*samplesPerSymbol)
	phase := 0.0
	spacing := float64(sampleRate) / float64(samplesPerSymbol)
	position := 0
	for _, symbol := range symbols {
		frequency := centerHz + (float64(symbol)-1.5)*spacing
		step := 2 * math.Pi * frequency / float64(sampleRate)
		for i := 0; i < samplesPerSymbol; i++ {
			out[position] = int16(math.Round(math.Sin(phase) * 24000))
			position++
			phase += step
			if phase >= 2*math.Pi {
				phase -= 2 * math.Pi
			}
		}
	}
	return out
}
