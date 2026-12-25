package main

import (
	"math"
	"testing"
)

func TestWSPRtoneFrequencies(t *testing.T) {
	want := []float64{
		1497.802734375,
		1499.267578125,
		1500.732421875,
		1502.197265625,
	}

	for symbol := 0; symbol < len(want); symbol++ {
		got := toneFrequency(1500.0, byte(symbol))
		if math.Abs(got-want[symbol]) > 1e-9 {
			t.Errorf("symbol %d: got %.9f Hz, want %.9f Hz", symbol, got, want[symbol])
		}
	}
}

func TestModulateProducesExpectedSampleCount(t *testing.T) {
	symbols := []byte{0, 1, 2, 3}
	samples := modulate(symbols, defaultCenterToneHz, defaultAmplitude)
	want := len(symbols) * samplesPerSymbol
	if len(samples) != want {
		t.Fatalf("got %d samples, want %d", len(samples), want)
	}
}
