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

func TestSelectMessageType(t *testing.T) {
	cases := []struct {
		requested, callsign, locator, want string
	}{
		{"auto", "PD2K", "JO21", "1"},
		{"auto", "PJ4/K1ABC", "", "2"},
		{"auto", "K1ABC", "FN42AX", "3"},
		{"auto", "PJ4/K1ABC", "FK52UD", "3"},
		{"2", "PJ4/K1ABC", "", "2"},
		{"3", "K1ABC", "FN42AX", "3"},
	}
	for _, tc := range cases {
		got, err := selectMessageType(tc.requested, tc.callsign, tc.locator)
		if err != nil {
			t.Errorf("selectMessageType(%q, %q, %q): %v", tc.requested, tc.callsign, tc.locator, err)
			continue
		}
		if got != tc.want {
			t.Errorf("selectMessageType(%q, %q, %q) = %q, want %q", tc.requested, tc.callsign, tc.locator, got, tc.want)
		}
	}
	if _, err := selectMessageType("4", "K1ABC", "FN42"); err == nil {
		t.Error("selectMessageType accepted unsupported type 4")
	}
}
