// SPDX-License-Identifier: GPL-3.0-or-later
package wsprd

import (
	"math"
	"testing"
)

func TestAveragePowerSpectrumFindsToneBin(t *testing.T) {
	const (
		sampleRate = 375.0
		fftSize    = 512
		toneBin    = 7
	)
	baseband := make([]complex64, 1024)
	frequency := float64(toneBin) * sampleRate / fftSize
	for i := range baseband {
		angle := 2 * math.Pi * frequency * float64(i) / sampleRate
		baseband[i] = complex(float32(math.Cos(angle)), float32(math.Sin(angle)))
	}
	power, err := AveragePowerSpectrum(baseband)
	if err != nil {
		t.Fatal(err)
	}
	peakIndex := 0
	for i := 1; i < len(power); i++ {
		if power[i] > power[peakIndex] {
			peakIndex = i
		}
	}
	want := fftSize/2 + toneBin
	if peakIndex != want {
		t.Fatalf("spectrum peak at bin %d, want %d", peakIndex, want)
	}
}

func TestNormalizeSpectrumUsesThirtyPercentileNoiseFloor(t *testing.T) {
	var bins [512]float64
	for i := range bins {
		bins[i] = 1
	}
	got, err := NormalizeSpectrum(bins)
	if err != nil {
		t.Fatal(err)
	}
	if got.NoiseLevel != 7 {
		t.Fatalf("noise level %.6f, want 7", got.NoiseLevel)
	}
	wantMinSNR := float32(math.Pow(10.0, -8.0/10.0))
	wantFloor := float64(float32(0.1 * float64(wantMinSNR)))
	for i, value := range got.Normalized {
		if value != wantFloor {
			t.Fatalf("normalized[%d] = %.12f, want float32 floor %.12f", i, value, wantFloor)
		}
	}
}

func TestNormalizeSpectrumUsesFloat32Smoothing(t *testing.T) {
	var bins [wsprdSpectrumFFTSize]float64
	for i := range bins {
		bins[i] = 0.1
	}

	got, err := NormalizeSpectrum(bins)
	if err != nil {
		t.Fatal(err)
	}
	var want float32
	for i := 0; i < wsprdSpectrumSmooth; i++ {
		want += float32(0.1)
	}
	if got.Smoothed[205] != float64(want) {
		t.Fatalf("smoothed[205] = %.12g, want float32 accumulation %.12g", got.Smoothed[205], float64(want))
	}
	if got.NoiseLevel != float64(want) {
		t.Fatalf("noise level %.12g, want float32 percentile %.12g", got.NoiseLevel, float64(want))
	}
}

func TestComputePowerSpectrogramMatchesAverageSpectrum(t *testing.T) {
	baseband := make([]complex64, 2048)
	for i := range baseband {
		angle := 2 * math.Pi * 13 * float64(i) / 512
		baseband[i] = complex(float32(math.Cos(angle)), float32(math.Sin(angle)*0.25))
	}

	spectrogram, err := ComputePowerSpectrogram(baseband)
	if err != nil {
		t.Fatal(err)
	}
	if spectrogram.FrameCount() != 15 {
		t.Fatalf("got %d frames, want 15", spectrogram.FrameCount())
	}
	averaged, err := AveragePowerSpectrum(baseband)
	if err != nil {
		t.Fatal(err)
	}
	for bin := 0; bin < wsprdSpectrumFFTSize; bin++ {
		var want float32
		for frame := 0; frame < spectrogram.frames; frame++ {
			want += spectrogram.power[bin*spectrogram.frames+frame]
		}
		if averaged[bin] != float64(want) {
			t.Fatalf("average spectrum bin %d = %.6f, spectrogram sum %.6f", bin, averaged[bin], want)
		}
	}
}
