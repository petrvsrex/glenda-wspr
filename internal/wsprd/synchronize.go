// SPDX-License-Identifier: GPL-3.0-or-later
package wsprd

import (
	"errors"
	"fmt"
	"math"

	"github.com/petrvsrex/glenda-wspr/internal/wspr"
)

const (
	wsprdSyncSymbols       = 162
	wsprdSyncFrequencyBins = 1
	wsprdSyncFirstTimeBin  = -10
	wsprdSyncEndTimeBin    = 22 // exclusive
	wsprdDefaultMaxDriftHz = 4
	wsprdBasebandBinHz     = float64(WSPR2BasebandSampleRate) / wsprdSpectrumFFTSize
)

// CoarseSyncOptions controls wsprd's initial joint search of frequency, time
// offset and linear frequency drift. The upstream default searches +/-4 Hz.
type CoarseSyncOptions struct {
	MaxDriftHz int
}

// DefaultCoarseSyncOptions returns wsprd's default +/-4 Hz drift search.
func DefaultCoarseSyncOptions() CoarseSyncOptions {
	return CoarseSyncOptions{MaxDriftHz: wsprdDefaultMaxDriftHz}
}

// CoarseSync contains the best coarse synchronization hypothesis for one
// acquired spectral candidate. TimeOffsetSeconds is relative to wsprd's
// nominal 2-second start time; StartOffsetSamples is relative to the beginning
// of the complex baseband recording. DriftHz is the end-to-end linear drift
// across the 162-symbol transmission, with zero drift at its midpoint.
type CoarseSync struct {
	CandidateIndex     int       `json:"candidate_index"`
	Candidate          Candidate `json:"candidate"`
	StartOffsetSamples int       `json:"start_offset_samples"`
	TimeOffsetSeconds  float64   `json:"time_offset_seconds"`
	FrequencyOffsetHz  float64   `json:"frequency_offset_hz"`
	DriftHz            int       `json:"drift_hz"`
	Sync               float64   `json:"sync"`
	ValidSymbols       int       `json:"valid_symbols"`
}

// FindCoarseSync searches the wsprd coarse grid for each spectral candidate.
// The search covers three adjacent frequency bins, 32 half-symbol time
// offsets, and integer drift values in [-MaxDriftHz,+MaxDriftHz]. Candidates
// remain in input order; this function does not deduplicate them or apply a
// sync threshold. Missing frames at recording edges are ignored in the metric
// rather than indexed outside the spectrogram.
func FindCoarseSync(spectrogram PowerSpectrogram, candidates []Candidate, options CoarseSyncOptions) ([]CoarseSync, error) {
	if !spectrogram.valid() {
		return nil, errors.New("invalid or empty power spectrogram")
	}
	if options.MaxDriftHz < 0 || options.MaxDriftHz > 20 {
		return nil, errors.New("maximum drift must be between 0 and 20 Hz")
	}
	if len(candidates) == 0 {
		return []CoarseSync{}, nil
	}

	// The coarse metric repeatedly reads square-root power for four tone bins.
	// Prepare it once per spectrogram instead of evaluating sqrt in the inner
	// frequency/time/drift/symbol loops.
	amplitudes := make([]float32, len(spectrogram.power))
	for i, power := range spectrogram.power {
		if power < 0 || math.IsNaN(float64(power)) || math.IsInf(float64(power), 0) {
			return nil, fmt.Errorf("spectrogram power value %d is invalid", i)
		}
		amplitudes[i] = float32(math.Sqrt(float64(power)))
	}

	syncBits := wspr.SyncSequence()
	results := make([]CoarseSync, 0, len(candidates))
	for candidateIndex, candidate := range candidates {
		if math.IsNaN(candidate.FrequencyOffsetHz) || math.IsInf(candidate.FrequencyOffsetHz, 0) {
			return nil, fmt.Errorf("candidate %d has a non-finite frequency offset", candidateIndex)
		}
		if math.Abs(candidate.FrequencyOffsetHz) > float64(WSPR2BasebandSampleRate)/2 {
			return nil, fmt.Errorf("candidate %d frequency offset %.3f Hz is outside baseband", candidateIndex, candidate.FrequencyOffsetHz)
		}

		initialBin := int(candidate.FrequencyOffsetHz/wsprdBasebandBinHz) + wsprdSpectrumFFTSize/2
		best := CoarseSync{
			CandidateIndex: candidateIndex,
			Candidate:      candidate,
			Sync:           -math.MaxFloat64,
		}
		found := false

		// Loop ordering and strict-greater-than tie handling follow wsprd.c.
		for frequencyBin := initialBin - wsprdSyncFrequencyBins; frequencyBin <= initialBin+wsprdSyncFrequencyBins; frequencyBin++ {
			for timeBin := wsprdSyncFirstTimeBin; timeBin < wsprdSyncEndTimeBin; timeBin++ {
				for drift := -options.MaxDriftHz; drift <= options.MaxDriftHz; drift++ {
					var signedEnergy, totalAmplitude float32
					validSymbols := 0

					for symbol := 0; symbol < wsprdSyncSymbols; symbol++ {
						frame := timeBin + 2*symbol
						if frame < 0 || frame >= spectrogram.frames {
							continue
						}

						driftOffset := ((float64(symbol) - 81.0) / 81.0) * float64(drift) / (2.0 * wsprdBasebandBinHz)
						// C assigns the complete floating-point expression to int.
						// Truncating only the drift term would differ for negative drift.
						center := int(float64(frequencyBin) + driftOffset)
						if center-3 < 0 || center+3 >= wsprdSpectrumFFTSize {
							continue
						}

						p0 := amplitudes[(center-3)*spectrogram.frames+frame]
						p1 := amplitudes[(center-1)*spectrogram.frames+frame]
						p2 := amplitudes[(center+1)*spectrogram.frames+frame]
						p3 := amplitudes[(center+3)*spectrogram.frames+frame]

						toneContrast := (p1 + p3) - (p0 + p2)
						if syncBits[symbol] == 1 {
							signedEnergy += toneContrast
						} else {
							signedEnergy -= toneContrast
						}
						totalAmplitude += p0 + p1 + p2 + p3
						validSymbols++
					}

					if validSymbols == 0 || totalAmplitude <= 0 {
						continue
					}
					score := float64(signedEnergy / totalAmplitude)
					if !found || score > best.Sync {
						found = true
						shiftSamples := 128 * (timeBin + 1)
						best.StartOffsetSamples = shiftSamples
						best.TimeOffsetSeconds = float64(shiftSamples)/WSPR2BasebandSampleRate - 2.0
						best.FrequencyOffsetHz = float64(frequencyBin-wsprdSpectrumFFTSize/2) * wsprdBasebandBinHz
						best.DriftHz = drift
						best.Sync = score
						best.ValidSymbols = validSymbols
					}
				}
			}
		}

		if !found {
			return nil, fmt.Errorf("candidate %d has no usable synchronization samples", candidateIndex)
		}
		results = append(results, best)
	}
	return results, nil
}
