// SPDX-License-Identifier: GPL-3.0-or-later
package wsprd

import (
	"errors"
	"fmt"
	"math"
)

// PowerSpectrogram stores the per-frame, FFT-shifted power values used by
// wsprd's coarse synchronization search. Values are laid out as
// bin*Frames+frame, matching the upstream ps[512][nffts] indexing.
type PowerSpectrogram struct {
	frames int
	power  []float32
}

// FrameCount returns the number of 512-point FFT frames in the spectrogram.
func (s PowerSpectrogram) FrameCount() int { return s.frames }

func (s PowerSpectrogram) valid() bool {
	return s.frames > 0 && len(s.power) == wsprdSpectrumFFTSize*s.frames
}

// ComputePowerSpectrogram calculates the per-frame 512-point power spectra
// that wsprd uses for timing, frequency and drift acquisition. Frames are
// windowed with sin(0.006147931*j), start 128 samples apart, and are shifted so
// bin 256 is baseband DC. The final frame is zero-padded when necessary.
func ComputePowerSpectrogram(baseband []complex64) (PowerSpectrogram, error) {
	if len(baseband) < wsprdSpectrumFFTSize {
		return PowerSpectrogram{}, errors.New("at least 512 baseband samples are required")
	}

	blocks := len(baseband) / wsprdSpectrumFFTSize
	if blocks > int(^uint(0)>>1)/4 {
		return PowerSpectrogram{}, errors.New("baseband is too large for spectrogram frame count")
	}
	frames := 4*blocks - 1
	if frames < 1 || frames > int(^uint(0)>>1)/wsprdSpectrumFFTSize {
		return PowerSpectrogram{}, errors.New("invalid spectrogram dimensions")
	}

	plan, err := newMixedFFTPlan(wsprdSpectrumFFTSize)
	if err != nil {
		return PowerSpectrogram{}, fmt.Errorf("create spectrum FFT plan: %w", err)
	}

	result := PowerSpectrogram{
		frames: frames,
		power:  make([]float32, wsprdSpectrumFFTSize*frames),
	}
	windowed := make([]complex64, wsprdSpectrumFFTSize)
	transformed := make([]complex64, wsprdSpectrumFFTSize)
	work := make([]complex64, wsprdSpectrumFFTSize)

	for frame := 0; frame < frames; frame++ {
		start := frame * wsprdSpectrumHop
		for sample := 0; sample < wsprdSpectrumFFTSize; sample++ {
			index := start + sample
			if index >= len(baseband) {
				windowed[sample] = 0
				continue
			}
			// This is the sine window used by wsprd.c (0.006147931 radians/sample).
			window := float32(math.Sin(0.006147931 * float64(sample)))
			windowed[sample] = baseband[index] * complex(window, 0)
		}
		plan.transformInto(transformed, work, windowed, 0, 1, false)

		for bin := 0; bin < wsprdSpectrumFFTSize; bin++ {
			shifted := bin + wsprdSpectrumFFTSize/2
			if shifted >= wsprdSpectrumFFTSize {
				shifted -= wsprdSpectrumFFTSize
			}
			value := transformed[shifted]
			re, im := float64(real(value)), float64(imag(value))
			result.power[bin*frames+frame] = float32(re*re + im*im)
		}
	}
	return result, nil
}
