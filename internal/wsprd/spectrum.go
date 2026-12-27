// SPDX-License-Identifier: GPL-3.0-or-later
package wsprd

import (
	"errors"
	"math"
	"sort"
)

const (
	wsprdSpectrumFFTSize = 512
	wsprdSpectrumHop     = 128
	wsprdSpectrumSmooth  = 7
	wsprdSpectrumBins    = 411
)

// Spectrum contains wsprd-compatible averaged and normalized spectral power.
// Bins is FFT-shifted raw power; Smoothed and Normalized cover approximately
// +/-150 Hz around the WSPR audio-band centre.
type Spectrum struct {
	Bins       [wsprdSpectrumFFTSize]float64
	Smoothed   [wsprdSpectrumBins]float64
	Normalized [wsprdSpectrumBins]float64
	NoiseLevel float64
}

// AveragePowerSpectrum applies wsprd's 512-point, 2-symbol windowed FFT with
// 128-sample hops and sums the resulting power spectra. The baseband sample
// rate is 375 Hz. Windows extending beyond the supplied slice are zero-padded,
// matching wsprd's fixed-size working buffer at the end of the recording.
func AveragePowerSpectrum(baseband []complex64) ([wsprdSpectrumFFTSize]float64, error) {
	var averaged [wsprdSpectrumFFTSize]float64
	spectrogram, err := ComputePowerSpectrogram(baseband)
	if err != nil {
		return averaged, err
	}
	for bin := 0; bin < wsprdSpectrumFFTSize; bin++ {
		var sum float32
		for frame := 0; frame < spectrogram.frames; frame++ {
			sum += spectrogram.power[bin*spectrogram.frames+frame]
		}
		averaged[bin] = float64(sum)
	}
	return averaged, nil
}

// NormalizeSpectrum reproduces wsprd's seven-bin boxcar smoothing, 30th
// percentile noise estimate and linear noise normalization. The normalized
// values are relative linear power, not dB SNR estimates.
func NormalizeSpectrum(bins [wsprdSpectrumFFTSize]float64) (Spectrum, error) {
	var result Spectrum
	result.Bins = bins
	const halfWindow = wsprdSpectrumSmooth / 2
	var smoothed [wsprdSpectrumBins]float32
	for i := 0; i < wsprdSpectrumBins; i++ {
		center := wsprdSpectrumFFTSize/2 - 205 + i
		for offset := -halfWindow; offset <= halfWindow; offset++ {
			smoothed[i] += float32(bins[center+offset])
		}
		result.Smoothed[i] = float64(smoothed[i])
	}

	noise := make([]float32, wsprdSpectrumBins)
	copy(noise, smoothed[:])
	sort.Slice(noise, func(i, j int) bool { return noise[i] < noise[j] })
	noiseLevel := noise[122] // 123/411: the 30th percentile.
	result.NoiseLevel = float64(noiseLevel)
	if noiseLevel <= 0 || math.IsNaN(float64(noiseLevel)) || math.IsInf(float64(noiseLevel), 0) {
		return Spectrum{}, errors.New("spectrum noise estimate is not positive and finite")
	}

	// wsprd stores min_snr as float after evaluating pow() in double.
	minSNR := float32(math.Pow(10.0, -8.0/10.0))
	// The C literal 0.1 promotes min_snr to double before assignment to float.
	floor := float32(0.1 * float64(minSNR))
	for i, power := range smoothed {
		// The 1.0 literal promotes this expression to double; smspec[i] is
		// then assigned back to float.
		normalized := float32(float64(power)/float64(noiseLevel) - 1.0)
		if normalized < minSNR {
			normalized = floor
		}
		result.Normalized[i] = float64(normalized)
	}
	return result, nil
}
