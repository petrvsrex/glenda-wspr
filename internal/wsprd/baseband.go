// SPDX-License-Identifier: GPL-3.0-or-later
package wsprd

import (
	"errors"
	"fmt"
	"math"
)

const (
	// WSPR-2 audio is sampled at 12 kHz and channelized around 1500 Hz.
	WSPR2AudioSampleRate = 12000
	WSPR2AudioCenterHz   = 1500.0

	// wsprd's WSPR-2 readwavfile() path produces 46,080 complex samples at
	// 375 Hz from an FFT of 46,080*32 real input samples.
	WSPR2BasebandSampleRate = 375
	WSPR2BasebandSamples    = 46080
	wsprdInputSeconds       = 114
	wsprdDecimation         = 32
)

// DownconvertWSPR2 reproduces the channelization performed by wsprd.c's
// readwavfile() for ordinary WSPR-2 WAV input: a real FFT at 12 kHz, selection
// of the 375 Hz band centred on 1500 Hz, and a complex inverse FFT.
//
// The result contains 46,080 complex samples at 375 Hz. Short input is
// zero-padded and input beyond the first 114 seconds is ignored, matching the
// reference routine. This is WSPR-2 mode (the two-minute transmission
// schedule), not WSPR message Type 2.
func DownconvertWSPR2(samples []int16, sampleRate int) ([]complex64, error) {
	if sampleRate != WSPR2AudioSampleRate {
		return nil, fmt.Errorf("WSPR-2 preprocessing requires %d Hz audio; got %d Hz", WSPR2AudioSampleRate, sampleRate)
	}
	if len(samples) == 0 {
		return nil, errors.New("WSPR-2 preprocessing requires audio samples")
	}

	inputFFTSize := WSPR2BasebandSamples * wsprdDecimation
	maxInputSamples := wsprdInputSeconds * WSPR2AudioSampleRate
	if len(samples) > maxInputSamples {
		samples = samples[:maxInputSamples]
	}
	return downconvertWithFFT(samples, sampleRate, inputFFTSize, WSPR2BasebandSamples, WSPR2AudioCenterHz)
}

// downconvertWithFFT implements wsprd's FFT-bin channelization with explicit
// sizes so it can be tested using small transforms as well as production data.
func downconvertWithFFT(samples []int16, sampleRate, inputFFTSize, outputSize int, centerHz float64) ([]complex64, error) {
	if sampleRate <= 0 || inputFFTSize <= 0 || outputSize < 2 || outputSize%2 != 0 || inputFFTSize%outputSize != 0 {
		return nil, errors.New("invalid FFT channelizer dimensions")
	}
	if len(samples) > inputFFTSize {
		return nil, fmt.Errorf("input has %d samples; FFT size is %d", len(samples), inputFFTSize)
	}
	if math.IsNaN(centerHz) || math.IsInf(centerHz, 0) || centerHz <= 0 || centerHz >= float64(sampleRate)/2 {
		return nil, errors.New("channel centre frequency must be inside the positive Nyquist range")
	}

	forwardPlan, err := newMixedFFTPlan(inputFFTSize)
	if err != nil {
		return nil, fmt.Errorf("create input FFT plan: %w", err)
	}
	input := make([]complex64, inputFFTSize)
	for i, sample := range samples {
		input[i] = complex(float32(sample)/32768.0, 0)
	}
	transformed, err := forwardPlan.transform(input, false)
	if err != nil {
		return nil, fmt.Errorf("forward FFT: %w", err)
	}

	binWidth := float64(sampleRate) / float64(inputFFTSize)
	centerBin := int(centerHz/binWidth + 0.5)
	halfBand := outputSize / 2
	if centerBin-halfBand < 0 || centerBin+halfBand >= inputFFTSize/2 {
		return nil, errors.New("requested channel does not fit inside the positive FFT spectrum")
	}

	// Keep the positive-frequency bins around the audio carrier and wrap them
	// into ordinary FFT order: DC first, positive baseband frequencies next,
	// then negative baseband frequencies. This mirrors wsprd.c's i0/j logic.
	channel := make([]complex64, outputSize)
	for i := 0; i < outputSize; i++ {
		j := centerBin + i
		if i > halfBand {
			j -= outputSize
		}
		channel[i] = transformed[j]
	}

	inversePlan, err := newMixedFFTPlan(outputSize)
	if err != nil {
		return nil, fmt.Errorf("create channel inverse FFT plan: %w", err)
	}
	baseband, err := inversePlan.transform(channel, true)
	if err != nil {
		return nil, fmt.Errorf("inverse channel FFT: %w", err)
	}
	// FFTW's backward transform is unnormalised. wsprd scales its output by
	// 1/1000 before passing it to the synchronizer/demodulator.
	const outputScale = float32(1.0 / 1000.0)
	for i := range baseband {
		baseband[i] *= complex(outputScale, 0)
	}
	return baseband, nil
}
