// SPDX-License-Identifier: GPL-3.0-or-later
package wsprd

import (
	"errors"
	"fmt"
	"math"
	"sort"
)

const (
	// WSPR2FrequencyBinWidthHz is the spacing between adjacent bins in the
	// 512-point spectrum at the 375 Hz baseband sample rate.
	WSPR2FrequencyBinWidthHz = float64(WSPR2BasebandSampleRate) / wsprdSpectrumFFTSize

	// WSPR2SNRBandwidthCorrectionDB converts the normalized peak power
	// estimate to wsprd's reported SNR in dB for ordinary WSPR-2 operation.
	WSPR2SNRBandwidthCorrectionDB = 26.3

	// WSPR2MinimumPeakPower is wsprd's -8 dB in-band threshold, expressed as
	// linear power relative to the estimated noise floor.
	WSPR2MinimumPeakPower = 0.15848931924611134

	// WSPR2MaximumAcquisitionCandidates is the fixed candidate-array capacity
	// used by the upstream wsprd implementation.
	WSPR2MaximumAcquisitionCandidates = 200
)

// Candidate is a local maximum in wsprd's normalized, averaged spectrum.
// FrequencyOffsetHz is relative to the selected 1500 Hz audio-channel centre;
// SignalToNoiseDB uses wsprd's WSPR-2 bandwidth correction.
type Candidate struct {
	Bin               int     `json:"bin"`
	FrequencyOffsetHz float64 `json:"frequency_offset_hz"`
	SignalToNoiseDB   float64 `json:"snr_db"`
	RelativePower     float64 `json:"relative_power"`
}

// CandidateOptions controls the spectrum-peak acquisition stage.
// MaxCandidates limits the returned, frequency-filtered candidates. The
// upstream acquisition array can hold at most 200 candidates, regardless of
// this output limit.
//
// MinOffsetHz and MaxOffsetHz are relative to the audio-channel centre. The
// regular wsprd default is +/-110 Hz; wideband mode uses +/-150 Hz.
type CandidateOptions struct {
	MaxCandidates  int
	MinOffsetHz    float64
	MaxOffsetHz    float64
	MoreCandidates bool
}

// DefaultCandidateOptions returns the regular wsprd search range and limit.
func DefaultCandidateOptions() CandidateOptions {
	return CandidateOptions{
		MaxCandidates: WSPR2MaximumAcquisitionCandidates,
		MinOffsetHz:   -110,
		MaxOffsetHz:   110,
	}
}

// WidebandCandidateOptions returns the wsprd -w search range and default
// candidate-array capacity.
func WidebandCandidateOptions() CandidateOptions {
	return CandidateOptions{
		MaxCandidates: WSPR2MaximumAcquisitionCandidates,
		MinOffsetHz:   -150,
		MaxOffsetHz:   150,
	}
}

// FindCandidates implements wsprd's first-stage candidate acquisition:
//
//  1. Find strict local maxima in the 411-bin normalized spectrum, scanning
//     from low to high frequency, with the upstream limit of 200 acquired
//     candidates.
//  2. Optionally add every third bin above the -8 dB in-band threshold (wsprd
//     -d behaviour).
//  3. Apply the requested frequency-offset range.
//  4. Sort by reported SNR, highest first, and apply MaxCandidates.
//
// The result is a ranked list for subsequent synchronization search. It does
// not establish that a peak is a WSPR signal.
func FindCandidates(spectrum Spectrum, options CandidateOptions) ([]Candidate, error) {
	if err := validateCandidateOptions(options); err != nil {
		return nil, err
	}
	if err := validateNormalizedSpectrum(spectrum.Normalized); err != nil {
		return nil, err
	}

	// wsprd stores the normalized spectrum and candidate measurements as
	// float. Re-round public float64 values here as well, so callers that build
	// a Spectrum directly still get the same strict-peak and threshold rules.
	var normalized [wsprdSpectrumBins]float32
	for bin, power := range spectrum.Normalized {
		normalized[bin] = float32(power)
	}
	minimumPeakPower := float32(WSPR2MinimumPeakPower)

	acquired := make([]Candidate, 0, WSPR2MaximumAcquisitionCandidates)
	for bin := 1; bin < wsprdSpectrumBins-1 && len(acquired) < WSPR2MaximumAcquisitionCandidates; bin++ {
		power := normalized[bin]
		if power > normalized[bin-1] && power > normalized[bin+1] {
			acquired = append(acquired, makeCandidate(bin, float64(power)))
		}
	}

	if options.MoreCandidates {
		for bin := 0; bin < wsprdSpectrumBins && len(acquired) < WSPR2MaximumAcquisitionCandidates; bin += 3 {
			power := normalized[bin]
			if power > minimumPeakPower {
				acquired = append(acquired, makeCandidate(bin, float64(power)))
			}
		}
	}

	minOffset := float32(options.MinOffsetHz)
	maxOffset := float32(options.MaxOffsetHz)
	filtered := acquired[:0]
	for _, candidate := range acquired {
		frequency := float32(candidate.FrequencyOffsetHz)
		if frequency >= minOffset && frequency <= maxOffset {
			filtered = append(filtered, candidate)
		}
	}

	// The upstream bubble sort swaps only strictly lower SNR values, keeping
	// scan order for ties. Stable sorting preserves that behaviour.
	sort.SliceStable(filtered, func(i, j int) bool {
		return filtered[i].SignalToNoiseDB > filtered[j].SignalToNoiseDB
	})

	if len(filtered) > options.MaxCandidates {
		filtered = filtered[:options.MaxCandidates]
	}
	return filtered, nil
}

func makeCandidate(bin int, relativePower float64) Candidate {
	power := float32(relativePower)
	binWidth := float32(WSPR2FrequencyBinWidthHz)
	frequency := float32(float32(bin-205) * binWidth)
	// log10 is double in C; the result is assigned to the float snr member.
	snr := float32(10*math.Log10(float64(power)) - float64(float32(WSPR2SNRBandwidthCorrectionDB)))
	return Candidate{
		Bin:               bin,
		FrequencyOffsetHz: float64(frequency),
		SignalToNoiseDB:   float64(snr),
		RelativePower:     float64(power),
	}
}

func validateCandidateOptions(options CandidateOptions) error {
	if options.MaxCandidates < 1 || options.MaxCandidates > WSPR2MaximumAcquisitionCandidates {
		return fmt.Errorf("maximum candidates must be between 1 and %d", WSPR2MaximumAcquisitionCandidates)
	}
	if math.IsNaN(options.MinOffsetHz) || math.IsInf(options.MinOffsetHz, 0) ||
		math.IsNaN(options.MaxOffsetHz) || math.IsInf(options.MaxOffsetHz, 0) {
		return errors.New("candidate frequency range must be finite")
	}
	if options.MinOffsetHz > options.MaxOffsetHz {
		return errors.New("minimum candidate frequency offset exceeds maximum")
	}
	return nil
}

func validateNormalizedSpectrum(values [wsprdSpectrumBins]float64) error {
	for bin, value := range values {
		if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
			return fmt.Errorf("normalized spectrum bin %d is not finite and non-negative", bin)
		}
	}
	return nil
}
