// SPDX-License-Identifier: GPL-3.0-or-later
package wsprd

import (
	"math"
	"testing"
)

func TestDownconvertWithFFTExtractsCarrierOffset(t *testing.T) {
	const (
		sampleRate = 12000
		fftSize    = 4800
		outputSize = 150
		frequency  = 1560.0
		amplitude  = 12000.0
	)
	samples := make([]int16, fftSize)
	for i := range samples {
		value := amplitude * math.Cos(2*math.Pi*frequency*float64(i)/sampleRate)
		samples[i] = int16(math.Round(value))
	}
	got, err := downconvertWithFFT(samples, sampleRate, fftSize, outputSize, WSPR2AudioCenterHz)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != outputSize {
		t.Fatalf("got %d baseband samples, want %d", len(got), outputSize)
	}

	// A real cosine contributes half its amplitude to the selected positive
	// frequency band. wsprd's IFFT is unnormalised and then scaled by 1/1000.
	wantMagnitude := float64(fftSize) * amplitude / (2 * 32768.0 * 1000.0)
	gotMagnitude := absComplex(got[0])
	if math.Abs(gotMagnitude-wantMagnitude) > wantMagnitude*0.01 {
		t.Fatalf("baseband magnitude %.8f, want %.8f", gotMagnitude, wantMagnitude)
	}
	wantStep := 2 * math.Pi * (frequency - WSPR2AudioCenterHz) / WSPR2BasebandSampleRate
	actualStep := math.Atan2(float64(imag(got[1]*complex(real(got[0]), -imag(got[0])))), float64(real(got[1]*complex(real(got[0]), -imag(got[0])))))
	if math.Abs(wrapPhase(actualStep-wantStep)) > 0.01 {
		t.Fatalf("baseband phase step %.6f rad, want %.6f rad", actualStep, wantStep)
	}
}

func TestDownconvertWithFFTRejectsOutOfBandTone(t *testing.T) {
	const (
		sampleRate = 12000
		fftSize    = 4800
		outputSize = 150
		frequency  = 1710.0 // 210 Hz above the 1500 Hz channel centre.
	)
	samples := make([]int16, fftSize)
	for i := range samples {
		samples[i] = int16(12000 * math.Cos(2*math.Pi*frequency*float64(i)/sampleRate))
	}
	got, err := downconvertWithFFT(samples, sampleRate, fftSize, outputSize, WSPR2AudioCenterHz)
	if err != nil {
		t.Fatal(err)
	}
	var peak float64
	for _, sample := range got {
		if magnitude := absComplex(sample); magnitude > peak {
			peak = magnitude
		}
	}
	if peak > 3e-5 {
		t.Fatalf("out-of-band tone leaked into channel: peak %.8f", peak)
	}
}

func TestDownconvertWSPR2ValidatesInput(t *testing.T) {
	if _, err := DownconvertWSPR2([]int16{1}, 8000); err == nil {
		t.Fatal("expected sample-rate error")
	}
	if _, err := DownconvertWSPR2(nil, WSPR2AudioSampleRate); err == nil {
		t.Fatal("expected empty-input error")
	}
}

func wrapPhase(value float64) float64 {
	for value > math.Pi {
		value -= 2 * math.Pi
	}
	for value < -math.Pi {
		value += 2 * math.Pi
	}
	return value
}

func TestDownconvertWSPR2ProductionTransformLength(t *testing.T) {
	// Exercise the exact 1,474,560-point production transform and 46,080-point
	// channel IFFT. Short input is intentionally zero-padded, as in wsprd.
	got, err := DownconvertWSPR2([]int16{12000, 0, -12000, 0}, WSPR2AudioSampleRate)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != WSPR2BasebandSamples {
		t.Fatalf("got %d baseband samples, want %d", len(got), WSPR2BasebandSamples)
	}
	for i, sample := range got {
		if math.IsNaN(float64(real(sample))) || math.IsInf(float64(real(sample)), 0) ||
			math.IsNaN(float64(imag(sample))) || math.IsInf(float64(imag(sample)), 0) {
			t.Fatalf("non-finite baseband sample at index %d: %v", i, sample)
		}
	}
}
