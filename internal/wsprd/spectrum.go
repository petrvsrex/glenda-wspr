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
	if len(baseband) < wsprdSpectrumFFTSize {
		return averaged, errors.New("at least 512 baseband samples are required")
	}
	fftCount := 4*(len(baseband)/wsprdSpectrumFFTSize) - 1
	if fftCount < 1 {
		return averaged, errors.New("not enough baseband samples for spectrum averaging")
	}
	plan, err := newMixedFFTPlan(wsprdSpectrumFFTSize)
	if err != nil {
		return averaged, err
	}
	windowed := make([]complex64, wsprdSpectrumFFTSize)
	transformed := make([]complex64, wsprdSpectrumFFTSize)
	work := make([]complex64, wsprdSpectrumFFTSize)
	for frame := 0; frame < fftCount; frame++ {
		start := frame * wsprdSpectrumHop
		for j := 0; j < wsprdSpectrumFFTSize; j++ {
			index := start + j
			if index >= len(baseband) {
				windowed[j] = 0
				continue
			}
			window := float32(math.Sin(0.006147931 * float64(j)))
			windowed[j] = baseband[index] * complex(window, 0)
		}
		plan.transformInto(transformed, work, windowed, 0, 1, false)
		for j := 0; j < wsprdSpectrumFFTSize; j++ {
			shifted := j + wsprdSpectrumFFTSize/2
			if shifted >= wsprdSpectrumFFTSize {
				shifted -= wsprdSpectrumFFTSize
			}
			value := transformed[shifted]
			realPart, imagPart := float64(real(value)), float64(imag(value))
			averaged[j] += realPart*realPart + imagPart*imagPart
		}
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
	for i := 0; i < wsprdSpectrumBins; i++ {
		center := wsprdSpectrumFFTSize/2 - 205 + i
		for offset := -halfWindow; offset <= halfWindow; offset++ {
			result.Smoothed[i] += bins[center+offset]
		}
	}

	noise := make([]float64, wsprdSpectrumBins)
	copy(noise, result.Smoothed[:])
	sort.Float64s(noise)
	result.NoiseLevel = noise[122] // 123/411: the 30th percentile.
	if result.NoiseLevel <= 0 || math.IsNaN(result.NoiseLevel) || math.IsInf(result.NoiseLevel, 0) {
		return Spectrum{}, errors.New("spectrum noise estimate is not positive and finite")
	}

	const minSNR = 0.15848931924611134 // 10^(-8/10)
	const floor = 0.1 * minSNR
	for i, power := range result.Smoothed {
		normalized := power/result.NoiseLevel - 1.0
		if normalized < minSNR {
			normalized = floor
		}
		result.Normalized[i] = normalized
	}
	return result, nil
}
