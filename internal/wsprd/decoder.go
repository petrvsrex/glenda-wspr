// SPDX-License-Identifier: GPL-3.0-or-later
package wsprd

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"sort"

	"github.com/petrvsrex/glenda-wspr/internal/wav"
	"github.com/petrvsrex/glenda-wspr/internal/wspr"
)

const (
	wsprdDefaultPasses             = 3
	wsprdDefaultMaxFineCandidates  = WSPR2MaximumAcquisitionCandidates
	wsprdDefaultMaxMessages        = 50
	wsprdFirstPassMinSync          = 0.12
	wsprdLaterPassMinSync          = 0.12
	wsprdDeepPassMinSync           = 0.10
	wsprdFineDuplicateFrequencyHz  = 0.05
	wsprdFineDuplicateStartSamples = 16

	// Capture raw demodulated soft symbols around the missing 170821_1734
	// signals. Frequencies are relative to the 1500 Hz channel centre.
	wsprdSoftSymbolCaptureMinFrequencyHz = -12.0
	wsprdSoftSymbolCaptureMaxFrequencyHz = 0.0
)

// DecoderOptions configures the complete WSPR-2 receive path. Zero-valued
// groups select wsprd-compatible defaults. Start with DefaultDecoderOptions
// when overriding only selected fields.
type DecoderOptions struct {
	Candidates            CandidateOptions  `json:"candidates"`
	Coarse                CoarseSyncOptions `json:"coarse_sync"`
	Fine                  FineSyncOptions   `json:"fine_sync"`
	Fano                  FanoOptions       `json:"fano"`
	BlockSizes            []int             `json:"block_sizes"`
	JitterOffsets         []int             `json:"jitter_offsets"`
	SymbolFactor          float64           `json:"symbol_factor"`
	BitMetric             bool              `json:"bit_metric"`
	MaxPasses             int               `json:"max_passes"`
	MaxFineCandidates     int               `json:"max_fine_candidates"`
	MaxMessages           int               `json:"max_messages"`
	FirstPassMinSync      float64           `json:"first_pass_min_sync"`
	LaterPassMinSync      float64           `json:"later_pass_min_sync"`
	DeepPassMinSync       float64           `json:"deep_pass_min_sync"`
	DuplicateFrequencyHz  float64           `json:"duplicate_frequency_hz"`
	DuplicateStartSamples int               `json:"duplicate_start_samples"`
}

// DefaultDecoderOptions returns a three-pass wsprd-compatible configuration.
// Spectral acquisition and fine synchronization both default to wsprd's
// 200-candidate pool. MaxFineCandidates remains an optional Glenda resource
// cap; lower it for slower targets when reduced sensitivity is acceptable.
// Timing jitter and pass-specific demodulation follow wsprd.c.
func DefaultDecoderOptions() DecoderOptions {
	return DecoderOptions{
		Candidates:            DefaultCandidateOptions(),
		Coarse:                DefaultCoarseSyncOptions(),
		Fine:                  DefaultFineSyncOptions(),
		Fano:                  DefaultFanoOptions(),
		BlockSizes:            []int{1, 2, 3},
		JitterOffsets:         defaultJitterOffsets(),
		SymbolFactor:          wsprdDefaultSymbolFact,
		MaxPasses:             wsprdDefaultPasses,
		MaxFineCandidates:     wsprdDefaultMaxFineCandidates,
		MaxMessages:           wsprdDefaultMaxMessages,
		FirstPassMinSync:      wsprdFirstPassMinSync,
		LaterPassMinSync:      wsprdLaterPassMinSync,
		DeepPassMinSync:       wsprdDeepPassMinSync,
		DuplicateFrequencyHz:  wsprdFineDuplicateFrequencyHz,
		DuplicateStartSamples: wsprdFineDuplicateStartSamples,
	}
}

// BlockDecodeTrial records one demodulation/FEC attempt for a candidate.
// JitterSamples records the additional baseband-sample offset tried by the
// upstream wsprd timing-recovery loop. The trial uses FineSync.StartSample
// plus this offset; zero is always attempted first.
type BlockDecodeTrial struct {
	JitterSamples   int     `json:"jitter_samples"`
	BlockSize       int     `json:"block_size"`
	BitMetric       bool    `json:"bit_metric"`
	RMS             float64 `json:"soft_symbol_rms,omitempty"`
	SoftSymbols     []uint8 `json:"soft_symbols,omitempty"`
	FanoCompleted   bool    `json:"fano_completed"`
	FanoMetric      int     `json:"fano_path_metric,omitempty"`
	FanoCycles      uint32  `json:"fano_cycles,omitempty"`
	FanoMaxProgress int     `json:"fano_max_progress,omitempty"`
	Status          string  `json:"status"`
	Error           string  `json:"error,omitempty"`
}

// captureWSPRSoftSymbols returns a copy of the pre-deinterleaved soft bytes for
// the diagnostic frequency window. These are the exact bytes subsequently
// passed into the WSPR deinterleaver and Fano decoder.
func captureWSPRSoftSymbols(frequencyOffsetHz float64, values [wsprdSymbolCount]uint8) []uint8 {
	if frequencyOffsetHz < wsprdSoftSymbolCaptureMinFrequencyHz ||
		frequencyOffsetHz > wsprdSoftSymbolCaptureMaxFrequencyHz {
		return nil
	}
	return append([]uint8(nil), values[:]...)
}

// CandidateAttempt records the outcome of processing one acquired spectral
// candidate in one pass. Every acquired candidate is retained, including
// fine-sync rejections and candidates outside the fine-sync shortlist.
type CandidateAttempt struct {
	Pass                    int                     `json:"pass"`
	CandidateIndex          int                     `json:"candidate_index"`
	Candidate               Candidate               `json:"candidate"`
	CoarseSync              float64                 `json:"coarse_sync"`
	CoarseStartSample       int                     `json:"coarse_start_sample"`
	CoarseTimeOffsetSeconds float64                 `json:"coarse_time_offset_seconds"`
	CoarseFrequencyOffsetHz float64                 `json:"coarse_frequency_offset_hz"`
	CoarseDriftHz           float64                 `json:"coarse_drift_hz"`
	CoarseValidSymbols      int                     `json:"coarse_valid_symbols"`
	FineSyncAttempted       bool                    `json:"fine_sync_attempted"`
	FineSearchApplied       bool                    `json:"fine_search_applied"`
	FineSync                float64                 `json:"fine_sync,omitempty"`
	StartSample             int                     `json:"start_sample,omitempty"`
	SelectedJitterSamples   int                     `json:"selected_jitter_samples,omitempty"`
	FrequencyOffsetHz       float64                 `json:"frequency_offset_hz,omitempty"`
	DriftHz                 float64                 `json:"drift_hz,omitempty"`
	BlockSize               int                     `json:"block_size,omitempty"`
	SoftSymbolRMS           float64                 `json:"soft_symbol_rms,omitempty"`
	FanoCompleted           bool                    `json:"fano_completed"`
	FanoMetric              int                     `json:"fano_metric,omitempty"`
	FanoCycles              uint32                  `json:"fano_cycles,omitempty"`
	FanoMaxProgress         int                     `json:"fano_max_progress,omitempty"`
	BlockTrials             []BlockDecodeTrial      `json:"block_trials,omitempty"`
	Message                 *wspr.DecodedMessage    `json:"message,omitempty"`
	Subtraction             *SignalSubtractionStats `json:"subtraction,omitempty"`
	SubtractionError        string                  `json:"subtraction_error,omitempty"`
	Status                  string                  `json:"status"`
	Error                   string                  `json:"error,omitempty"`
}

// DecodedSignal contains one accepted WSPR message and the measurements used
// to obtain and subtract it.
type DecodedSignal struct {
	Pass                  int                     `json:"pass"`
	Candidate             Candidate               `json:"candidate"`
	Coarse                CoarseSync              `json:"coarse"`
	Fine                  FineSync                `json:"fine"`
	SelectedJitterSamples int                     `json:"selected_jitter_samples"`
	Message               wspr.DecodedMessage     `json:"message"`
	PayloadWord           uint64                  `json:"payload_word"`
	BlockSize             int                     `json:"block_size"`
	SoftSymbolRMS         float64                 `json:"soft_symbol_rms"`
	FanoMetric            int                     `json:"fano_metric"`
	FanoCycles            uint32                  `json:"fano_cycles"`
	FanoMaxProgress       int                     `json:"fano_max_progress"`
	Subtraction           *SignalSubtractionStats `json:"subtraction,omitempty"`
	SubtractionError      string                  `json:"subtraction_error,omitempty"`
}

// DecodePassStats summarizes one complete acquisition/decode/subtraction
// pass. A pass always uses a fresh spectrum of the current residual signal.
type DecodePassStats struct {
	Pass               int     `json:"pass"`
	CoarseMaxDriftHz   int     `json:"coarse_max_drift_hz"`
	FineDriftRangeHz   float64 `json:"fine_drift_range_hz"`
	MinSyncThreshold   float64 `json:"min_sync_threshold"`
	CandidatesAcquired int     `json:"candidates_acquired"`
	FanoDecoded        int     `json:"fano_decoded"` // Successful trellis decodes, before WSPR payload validation.
	FECDecoded         int     `json:"fec_decoded"`  // Payloads accepted by the Go WSPR message unpacker.
	FineGridSearches   int     `json:"fine_grid_searches"`
	FineSyncAttempts   int     `json:"fine_sync_attempts"`
	FineSynchronized   int     `json:"fine_synchronized"`
	DecodeAttempts     int     `json:"decode_attempts"`
	BlockDecodeTrials  int     `json:"block_decode_trials"`
	FanoTimeouts       int     `json:"fano_timeouts"`
	RMSRejected        int     `json:"rms_rejected"`
	Decoded            int     `json:"decoded"`
	Subtracted         int     `json:"subtracted"`
	StopReason         string  `json:"stop_reason,omitempty"`
}

// DecoderResult contains all messages and diagnostics from the iterative
// decode. The input baseband is never modified; subtraction occurs on a
// private working copy that is discarded when decoding returns.
type DecoderResult struct {
	Messages []DecodedSignal    `json:"messages"`
	Passes   []DecodePassStats  `json:"passes"`
	Attempts []CandidateAttempt `json:"candidate_attempts"`
}

// DecodeWSPR2PCM16 converts a mono 12-kHz PCM recording to the 375-Hz complex
// WSPR-2 baseband and runs the iterative decoder. The WAV parser is separate;
// callers that already have decoded PCM samples can use this entry point.
func DecodeWSPR2PCM16(samples []int16, sampleRate int, options DecoderOptions) (DecoderResult, error) {
	baseband, err := DownconvertWSPR2(samples, sampleRate)
	if err != nil {
		return DecoderResult{}, fmt.Errorf("WSPR-2 channelization: %w", err)
	}
	return DecodeWSPR2(baseband, options)
}

// DecodeWSPR2WAV reads mono 16-bit PCM RIFF/WAVE audio and runs the iterative
// WSPR-2 decoder. Only the PCM WAV subset supported by internal/wav is accepted.
func DecodeWSPR2WAV(data []byte, options DecoderOptions) (DecoderResult, error) {
	sampleRate, samples, err := wav.ReadPCM16(bytes.NewReader(data))
	if err != nil {
		return DecoderResult{}, fmt.Errorf("read WSPR WAV: %w", err)
	}
	return DecodeWSPR2PCM16(samples, int(sampleRate), options)
}

// DecodeWSPR2 runs the complete native-Go WSPR-2 receive chain on 375-Hz
// complex baseband samples. It performs up to three passes by default. After
// a valid Fano decode, the corresponding coherent signal is subtracted from
// the working recording; the next pass recalculates its spectrum and searches
// the residual for weaker transmissions.
func DecodeWSPR2(baseband []complex64, options DecoderOptions) (DecoderResult, error) {
	options, err := normalizeDecoderOptions(options)
	if err != nil {
		return DecoderResult{}, err
	}
	if len(baseband) < wsprdSpectrumFFTSize {
		return DecoderResult{}, fmt.Errorf("WSPR-2 decoder requires at least %d baseband samples", wsprdSpectrumFFTSize)
	}
	for index, sample := range baseband {
		if !finite(float64(real(sample))) || !finite(float64(imag(sample))) {
			return DecoderResult{}, fmt.Errorf("baseband sample %d is not finite", index)
		}
	}

	working := append([]complex64(nil), baseband...)
	oscillators := make([]toneOscillator, wsprdSymbolCount*4)
	result := DecoderResult{
		Messages: make([]DecodedSignal, 0, options.MaxMessages),
		Passes:   make([]DecodePassStats, 0, options.MaxPasses),
		Attempts: make([]CandidateAttempt, 0),
	}

	previousPassDecoded := 0
	for pass := 0; pass < options.MaxPasses; pass++ {
		// wsprd skips its second pass when the first pass produced no
		// successful Fano decodes, but still runs the deep third pass.
		if pass == 1 && previousPassDecoded == 0 && options.MaxPasses > 2 {
			pass = 2
			if pass >= options.MaxPasses {
				break
			}
		}

		passOptions := options
		if pass == 2 {
			// Upstream disables both coarse and local drift refinement for the
			// deep block-demod pass (wsprd.c: ipass == 2).
			passOptions.Coarse.MaxDriftHz = 0
			passOptions.Fine.DriftSearchRangeHz = 0
		}
		minSync := passOptions.FirstPassMinSync
		if pass == 1 {
			minSync = passOptions.LaterPassMinSync
		} else if pass >= 2 {
			minSync = passOptions.DeepPassMinSync
		}

		passStats := DecodePassStats{
			Pass:             pass,
			CoarseMaxDriftHz: passOptions.Coarse.MaxDriftHz,
			FineDriftRangeHz: passOptions.Fine.DriftSearchRangeHz,
			MinSyncThreshold: minSync,
		}

		// Recalculate all spectral data from the current residual. This is the
		// essential feedback step after one or more coherent subtractions.
		spectrogram, err := ComputePowerSpectrogram(working)
		if err != nil {
			return result, fmt.Errorf("pass %d: compute power spectrogram: %w", pass, err)
		}
		averaged := averagePowerFromSpectrogram(spectrogram)
		if !hasPositivePower(averaged) {
			passStats.StopReason = "residual spectrum is empty"
			result.Passes = append(result.Passes, passStats)
			break
		}
		spectrum, err := NormalizeSpectrum(averaged)
		if err != nil {
			return result, fmt.Errorf("pass %d: normalize spectrum: %w", pass, err)
		}
		candidates, err := FindCandidates(spectrum, options.Candidates)
		if err != nil {
			return result, fmt.Errorf("pass %d: acquire candidates: %w", pass, err)
		}
		passStats.CandidatesAcquired = len(candidates)
		if len(candidates) == 0 {
			passStats.StopReason = "no spectral candidates"
			result.Passes = append(result.Passes, passStats)
			break
		}

		coarse, err := FindCoarseSync(spectrogram, candidates, passOptions.Coarse)
		if err != nil {
			return result, fmt.Errorf("pass %d: coarse synchronization: %w", pass, err)
		}
		// minsync2 is applied after refinement. FindFineSync independently
		// applies minsync1 (0.10) after its initial time/frequency/drift
		// refinement; do not discard weaker coarse hypotheses prematurely.
		ordered := append([]CoarseSync(nil), coarse...)
		// Preserve upstream candidate order when the complete acquired set fits
		// the shortlist. Only rank by coarse sync when Glenda's explicit
		// fine-sync resource cap would otherwise discard candidates.
		if len(ordered) > options.MaxFineCandidates {
			sort.SliceStable(ordered, func(i, j int) bool {
				if ordered[i].Sync == ordered[j].Sync {
					return ordered[i].Candidate.SignalToNoiseDB > ordered[j].Candidate.SignalToNoiseDB
				}
				return ordered[i].Sync > ordered[j].Sync
			})
			for _, skipped := range ordered[options.MaxFineCandidates:] {
				result.Attempts = append(result.Attempts, CandidateAttempt{
					Pass:                    pass,
					CandidateIndex:          skipped.CandidateIndex,
					Candidate:               skipped.Candidate,
					CoarseSync:              skipped.Sync,
					CoarseStartSample:       skipped.StartOffsetSamples,
					CoarseTimeOffsetSeconds: skipped.TimeOffsetSeconds,
					CoarseFrequencyOffsetHz: skipped.FrequencyOffsetHz,
					CoarseDriftHz:           float64(skipped.DriftHz),
					CoarseValidSymbols:      skipped.ValidSymbols,
					Status:                  "fine-sync-limit",
				})
			}
			ordered = ordered[:options.MaxFineCandidates]
		}

		type refinedCandidate struct {
			coarse  CoarseSync
			fine    FineSync
			attempt CandidateAttempt
		}
		refined := make([]refinedCandidate, 0, len(ordered))

		// wsprd first refines the complete shortlisted set, then deduplicates
		// near-identical hypotheses. If a later hypothesis has a stronger fine
		// sync score, it replaces the earlier one before any FEC attempt.
		for _, coarseSync := range ordered {
			attempt := CandidateAttempt{
				Pass:                    pass,
				CandidateIndex:          coarseSync.CandidateIndex,
				Candidate:               coarseSync.Candidate,
				CoarseSync:              coarseSync.Sync,
				CoarseStartSample:       coarseSync.StartOffsetSamples,
				CoarseTimeOffsetSeconds: coarseSync.TimeOffsetSeconds,
				CoarseFrequencyOffsetHz: coarseSync.FrequencyOffsetHz,
				CoarseDriftHz:           float64(coarseSync.DriftHz),
				CoarseValidSymbols:      coarseSync.ValidSymbols,
				Status:                  "fine-sync-pending",
			}
			attempt.FineSyncAttempted = true
			passStats.FineSyncAttempts++

			fine, fineErr := findFineSyncWithWorkspace(working, coarseSync, passOptions.Fine, oscillators)
			if fineErr != nil {
				attempt.Status = "fine-sync-error"
				attempt.Error = fineErr.Error()
				result.Attempts = append(result.Attempts, attempt)
				continue
			}

			attempt.FineSearchApplied = fine.FineSearchApplied
			if fine.FineSearchApplied {
				passStats.FineGridSearches++
			}
			attempt.FineSync = fine.Sync
			attempt.StartSample = fine.StartSample
			attempt.FrequencyOffsetHz = fine.FrequencyOffsetHz
			attempt.DriftHz = fine.DriftHz
			passStats.FineSynchronized++

			duplicateIndex := -1
			for index, prior := range refined {
				if absInt(prior.fine.StartSample-fine.StartSample) < options.DuplicateStartSamples &&
					math.Abs(prior.fine.FrequencyOffsetHz-fine.FrequencyOffsetHz) < options.DuplicateFrequencyHz {
					duplicateIndex = index
					break
				}
			}
			if duplicateIndex >= 0 {
				prior := refined[duplicateIndex]
				if fine.Sync > prior.fine.Sync {
					prior.attempt.Status = "duplicate-hypothesis"
					prior.attempt.Error = fmt.Sprintf(
						"replaced by stronger same-signal hypothesis near %.3f Hz / sample %d",
						fine.FrequencyOffsetHz, fine.StartSample,
					)
					result.Attempts = append(result.Attempts, prior.attempt)
					refined[duplicateIndex] = refinedCandidate{
						coarse:  coarseSync,
						fine:    fine,
						attempt: attempt,
					}
				} else {
					attempt.Status = "duplicate-hypothesis"
					attempt.Error = fmt.Sprintf(
						"same signal as stronger or equal hypothesis near %.3f Hz / sample %d",
						prior.fine.FrequencyOffsetHz, prior.fine.StartSample,
					)
					result.Attempts = append(result.Attempts, attempt)
				}
				continue
			}

			// wsprd's nwat list contains only candidates above minsync2;
			// weaker refined candidates do not participate in deduplication.
			if float32(fine.Sync) <= float32(minSync) {
				attempt.Status = "below-fine-sync-threshold"
				result.Attempts = append(result.Attempts, attempt)
				continue
			}
			refined = append(refined, refinedCandidate{
				coarse:  coarseSync,
				fine:    fine,
				attempt: attempt,
			})
		}

		// Only after refinement and duplicate replacement does wsprd apply
		// minsync2 and attempt FEC decoding.
		for _, candidate := range refined {
			coarseSync := candidate.coarse
			fine := candidate.fine
			attempt := candidate.attempt
			if float32(fine.Sync) <= float32(minSync) {
				attempt.Status = "below-fine-sync-threshold"
				result.Attempts = append(result.Attempts, attempt)
				continue
			}

			passStats.DecodeAttempts++
			decoded, demodulated, blockSize, decodeJitter, blockTrials, decodeErr := tryDecodeBlocksWithWorkspace(working, fine, options, pass, oscillators)
			attempt.BlockTrials = blockTrials
			passStats.BlockDecodeTrials += len(blockTrials)
			for _, trial := range blockTrials {
				switch trial.Status {
				case "fano-timeout":
					passStats.FanoTimeouts++
				case "rms-rejected":
					passStats.RMSRejected++
				}
			}
			if len(blockTrials) > 0 {
				last := blockTrials[len(blockTrials)-1]
				attempt.BlockSize = last.BlockSize
				attempt.SoftSymbolRMS = last.RMS
				attempt.FanoCompleted = last.FanoCompleted
				attempt.FanoMetric = last.FanoMetric
				attempt.FanoCycles = last.FanoCycles
				attempt.FanoMaxProgress = last.FanoMaxProgress
			}
			if decodeErr != nil {
				if errors.Is(decodeErr, ErrInvalidWSPRPayload) {
					passStats.FanoDecoded++
					attempt.SelectedJitterSamples = decodeJitter
					attempt.FanoCompleted = true
					attempt.Status = "fano-decoded-invalid-payload"
				} else {
					attempt.Status = "demod-or-fano-rejected"
				}
				attempt.Error = decodeErr.Error()
				if blockSize != 0 {
					attempt.BlockSize = blockSize
				}
				result.Attempts = append(result.Attempts, attempt)
				continue
			}

			passStats.FanoDecoded++
			attempt.BlockSize = blockSize
			attempt.SelectedJitterSamples = decodeJitter
			attempt.SoftSymbolRMS = demodulated.RMS
			attempt.FanoCompleted = true
			attempt.FanoMetric = decoded.Metric
			attempt.FanoCycles = decoded.Cycles
			attempt.FanoMaxProgress = decoded.MaxProgress
			messageCopy := decoded.Message
			attempt.Message = &messageCopy
			passStats.FECDecoded++

			signal := DecodedSignal{
				Pass:                  pass,
				Candidate:             fine.Candidate,
				Coarse:                coarseSync,
				Fine:                  fine,
				SelectedJitterSamples: decodeJitter,
				Message:               decoded.Message,
				PayloadWord:           decoded.PayloadWord,
				BlockSize:             blockSize,
				SoftSymbolRMS:         demodulated.RMS,
				FanoMetric:            decoded.Metric,
				FanoCycles:            decoded.Cycles,
				FanoMaxProgress:       decoded.MaxProgress,
			}
			// wsprd subtracts a valid decode before suppressing duplicate output
			// rows. Preserve that order so a duplicate decode can still expose a
			// weaker signal on the next pass.
			if options.MaxPasses > 1 {
				subtraction, subtractErr := SubtractDecodedSignal(working, fine, decoded.PayloadWord)
				if subtractErr != nil {
					signal.SubtractionError = subtractErr.Error()
					attempt.SubtractionError = subtractErr.Error()
				} else {
					signal.Subtraction = &subtraction
					attempt.Subtraction = &subtraction
					passStats.Subtracted++
				}
			}
			if isDuplicateDecodedSignal(result.Messages, decoded.Message, fine) {
				attempt.Status = "duplicate-message"
				result.Attempts = append(result.Attempts, attempt)
				continue
			}
			if len(result.Messages) >= options.MaxMessages {
				attempt.Status = "message-limit"
				result.Attempts = append(result.Attempts, attempt)
				passStats.StopReason = "maximum message count reached"
				break
			}

			result.Messages = append(result.Messages, signal)
			passStats.Decoded++
			attempt.Status = "decoded"
			if len(result.Messages) >= options.MaxMessages {
				passStats.StopReason = "maximum message count reached"
			}
			result.Attempts = append(result.Attempts, attempt)
			if len(result.Messages) >= options.MaxMessages {
				break
			}
		}

		if passStats.StopReason == "" {
			switch {
			case passStats.FanoDecoded == 0:
				passStats.StopReason = "Fano decoder produced no payload"
			case options.MaxPasses == 1:
				passStats.StopReason = "single-pass mode"
			case passStats.Subtracted == 0:
				passStats.StopReason = "no signal could be subtracted"
			}
		}
		result.Passes = append(result.Passes, passStats)
		previousPassDecoded = passStats.FanoDecoded

		// Unlike a simple "stop on first empty pass" loop, wsprd may perform
		// the deep third pass after an empty first or second pass.
		if len(result.Messages) >= options.MaxMessages {
			break
		}
	}

	sort.SliceStable(result.Attempts, func(i, j int) bool {
		if result.Attempts[i].Pass != result.Attempts[j].Pass {
			return result.Attempts[i].Pass < result.Attempts[j].Pass
		}
		return result.Attempts[i].CandidateIndex < result.Attempts[j].CandidateIndex
	})
	return result, nil
}

func normalizeDecoderOptions(options DecoderOptions) (DecoderOptions, error) {
	defaults := DefaultDecoderOptions()
	if isZeroCandidateOptions(options.Candidates) {
		options.Candidates = defaults.Candidates
	}
	if options.Coarse == (CoarseSyncOptions{}) {
		options.Coarse = defaults.Coarse
	}
	if options.Fine == (FineSyncOptions{}) {
		options.Fine = defaults.Fine
	}
	if options.Fano == (FanoOptions{}) {
		options.Fano = defaults.Fano
	}
	if len(options.BlockSizes) == 0 {
		options.BlockSizes = append([]int(nil), defaults.BlockSizes...)
	} else {
		options.BlockSizes = append([]int(nil), options.BlockSizes...)
	}
	if len(options.JitterOffsets) == 0 {
		options.JitterOffsets = defaults.JitterOffsets
	} else {
		options.JitterOffsets = append([]int(nil), options.JitterOffsets...)
	}
	if options.SymbolFactor == 0 {
		options.SymbolFactor = defaults.SymbolFactor
	}
	if options.MaxPasses == 0 {
		options.MaxPasses = defaults.MaxPasses
	}
	if options.MaxFineCandidates == 0 {
		options.MaxFineCandidates = defaults.MaxFineCandidates
	}
	if options.MaxMessages == 0 {
		options.MaxMessages = defaults.MaxMessages
	}
	if options.FirstPassMinSync == 0 {
		options.FirstPassMinSync = defaults.FirstPassMinSync
	}
	if options.LaterPassMinSync == 0 {
		options.LaterPassMinSync = defaults.LaterPassMinSync
	}
	if options.DeepPassMinSync == 0 {
		options.DeepPassMinSync = defaults.DeepPassMinSync
	}
	if options.DuplicateFrequencyHz == 0 {
		options.DuplicateFrequencyHz = defaults.DuplicateFrequencyHz
	}
	if options.DuplicateStartSamples == 0 {
		options.DuplicateStartSamples = defaults.DuplicateStartSamples
	}

	if options.MaxPasses < 1 || options.MaxPasses > 5 {
		return DecoderOptions{}, errors.New("maximum decoder passes must be between 1 and 5")
	}
	if options.MaxFineCandidates < 1 || options.MaxFineCandidates > WSPR2MaximumAcquisitionCandidates {
		return DecoderOptions{}, fmt.Errorf("maximum fine-sync candidates must be between 1 and %d", WSPR2MaximumAcquisitionCandidates)
	}
	if options.MaxMessages < 1 || options.MaxMessages > wsprdDefaultMaxMessages {
		return DecoderOptions{}, fmt.Errorf("maximum decoded messages must be between 1 and %d", wsprdDefaultMaxMessages)
	}
	if !finite(options.FirstPassMinSync) || options.FirstPassMinSync < -1 || options.FirstPassMinSync > 1 ||
		!finite(options.LaterPassMinSync) || options.LaterPassMinSync < -1 || options.LaterPassMinSync > 1 ||
		!finite(options.DeepPassMinSync) || options.DeepPassMinSync < -1 || options.DeepPassMinSync > 1 {
		return DecoderOptions{}, errors.New("decoder sync thresholds must be finite values between -1 and 1")
	}
	if !finite(options.DuplicateFrequencyHz) || options.DuplicateFrequencyHz <= 0 || options.DuplicateFrequencyHz > 20 {
		return DecoderOptions{}, errors.New("duplicate frequency tolerance must be greater than 0 and at most 20 Hz")
	}
	if options.DuplicateStartSamples < 1 || options.DuplicateStartSamples > wsprdSymbolSamples*10 {
		return DecoderOptions{}, errors.New("duplicate start-sample tolerance must be between 1 and 1620")
	}
	if !finite(options.SymbolFactor) || options.SymbolFactor <= 0 || options.SymbolFactor > 10000 {
		return DecoderOptions{}, errors.New("decoder symbol factor must be finite and between 0 and 10000")
	}
	seenBlocks := make(map[int]bool, len(options.BlockSizes))
	for _, size := range options.BlockSizes {
		if !validBlockSize(size) {
			return DecoderOptions{}, fmt.Errorf("unsupported noncoherent block size %d", size)
		}
		if seenBlocks[size] {
			return DecoderOptions{}, fmt.Errorf("duplicate noncoherent block size %d", size)
		}
		seenBlocks[size] = true
	}
	if len(options.JitterOffsets) == 0 || options.JitterOffsets[0] != 0 || len(options.JitterOffsets) > 17 {
		return DecoderOptions{}, errors.New("jitter offsets must start with zero and contain between 1 and 17 entries")
	}
	seenJitter := make(map[int]bool, len(options.JitterOffsets))
	for _, offset := range options.JitterOffsets {
		if offset < -64 || offset > 64 || seenJitter[offset] {
			return DecoderOptions{}, errors.New("jitter offsets must be unique values between -64 and 64 samples")
		}
		seenJitter[offset] = true
	}
	if _, err := normalizeFanoOptions(options.Fano); err != nil {
		return DecoderOptions{}, fmt.Errorf("Fano options: %w", err)
	}
	if err := validateCandidateOptions(options.Candidates); err != nil {
		return DecoderOptions{}, fmt.Errorf("candidate options: %w", err)
	}
	if options.Coarse.MaxDriftHz < 0 || options.Coarse.MaxDriftHz > 20 {
		return DecoderOptions{}, errors.New("coarse maximum drift must be between 0 and 20 Hz")
	}
	if err := validateFineSyncOptions(options.Fine); err != nil {
		return DecoderOptions{}, fmt.Errorf("fine-sync options: %w", err)
	}
	return options, nil
}

func isZeroCandidateOptions(options CandidateOptions) bool {
	return options == (CandidateOptions{})
}

func averagePowerFromSpectrogram(spectrogram PowerSpectrogram) [wsprdSpectrumFFTSize]float64 {
	var averaged [wsprdSpectrumFFTSize]float64
	if !spectrogram.valid() {
		return averaged
	}
	for bin := 0; bin < wsprdSpectrumFFTSize; bin++ {
		var sum float32
		for frame := 0; frame < spectrogram.frames; frame++ {
			sum += spectrogram.power[bin*spectrogram.frames+frame]
		}
		averaged[bin] = float64(sum)
	}
	return averaged
}

func hasPositivePower(power [wsprdSpectrumFFTSize]float64) bool {
	for _, value := range power {
		if value > 0 && finite(value) {
			return true
		}
	}
	return false
}

type blockDecodePlan struct {
	BlockSize int
	BitMetric bool
}

func decodeBlockPlan(pass int, options DecoderOptions) []blockDecodePlan {
	// wsprd uses one-symbol noncoherent detection in the first two passes.
	if pass < 2 {
		return []blockDecodePlan{{BlockSize: 1, BitMetric: options.BitMetric}}
	}

	// Its final pass tries block sizes 1, 2 and 3, then retries one-symbol
	// detection with bit-by-bit normalization (bitmetric=1).
	plan := make([]blockDecodePlan, 0, len(options.BlockSizes)+1)
	for _, size := range options.BlockSizes {
		plan = append(plan, blockDecodePlan{BlockSize: size})
	}
	return append(plan, blockDecodePlan{BlockSize: 1, BitMetric: true})
}

func defaultJitterOffsets() []int {
	// wsprd order: 0, -8, +8, -16, +16, ... -64, +64.
	offsets := []int{0}
	for magnitude := 8; magnitude <= 64; magnitude += 8 {
		offsets = append(offsets, -magnitude, magnitude)
	}
	return offsets
}

func tryDecodeBlocks(baseband []complex64, fine FineSync, options DecoderOptions, pass int) (FanoResult, DemodulatedSymbols, int, int, []BlockDecodeTrial, error) {
	return tryDecodeBlocksWithWorkspace(baseband, fine, options, pass, nil)
}

func tryDecodeBlocksWithWorkspace(baseband []complex64, fine FineSync, options DecoderOptions, pass int, oscillators []toneOscillator) (FanoResult, DemodulatedSymbols, int, int, []BlockDecodeTrial, error) {
	var lastErr error
	var lastResult FanoResult
	var lastDemodulated DemodulatedSymbols
	lastBlock := 0
	plan := decodeBlockPlan(pass, options)
	trials := make([]BlockDecodeTrial, 0, len(plan)*len(options.JitterOffsets))
	if len(oscillators) < wsprdSymbolCount*4 {
		oscillators = make([]toneOscillator, wsprdSymbolCount*4)
	}
	fillToneOscillators(oscillators, fine.FrequencyOffsetHz, fine.DriftHz)

	for _, block := range plan {
		for _, jitter := range options.JitterOffsets {
			jitteredFine := fine
			jitteredFine.StartSample += jitter
			jitteredFine.TimeOffsetSeconds += float64(jitter) / float64(WSPR2BasebandSampleRate)
			trial := BlockDecodeTrial{
				JitterSamples: jitter,
				BlockSize:     block.BlockSize,
				BitMetric:     block.BitMetric,
			}
			demodulated, err := noncoherentSequenceDetectionPrepared(baseband, jitteredFine, NoncoherentOptions{
				BlockSize:    block.BlockSize,
				SymbolFactor: options.SymbolFactor,
				BitMetric:    block.BitMetric,
			}, oscillators)
			if err != nil {
				trial.Status = "demod-error"
				trial.Error = err.Error()
				trials = append(trials, trial)
				lastErr = fmt.Errorf("block size %d jitter %+d demodulation: %w", block.BlockSize, jitter, err)
				lastBlock = block.BlockSize
				continue
			}

			trial.SoftSymbols = captureWSPRSoftSymbols(fine.FrequencyOffsetHz, demodulated.Values)
			decoded, decodeErr := DecodeDemodulated(demodulated, options.Fano)
			trial.RMS = demodulated.RMS
			trial.FanoMetric = decoded.Metric
			trial.FanoCycles = decoded.Cycles
			trial.FanoMaxProgress = decoded.MaxProgress
			trial.FanoCompleted = decoded.Cycles > 0 && !errors.Is(decodeErr, ErrFanoTimeout)
			if decodeErr == nil {
				trial.Status = "decoded"
				trial.FanoCompleted = true
				trials = append(trials, trial)
				return decoded, demodulated, block.BlockSize, jitter, trials, nil
			}
			if errors.Is(decodeErr, ErrInvalidWSPRPayload) {
				trial.Status = "fano-decoded-invalid-payload"
				trial.FanoCompleted = true
				trial.Error = decodeErr.Error()
				trials = append(trials, trial)
				return decoded, demodulated, block.BlockSize, jitter, trials, decodeErr
			}
			switch {
			case errors.Is(decodeErr, ErrFanoRMSBelowLimit):
				trial.Status = "rms-rejected"
			case errors.Is(decodeErr, ErrFanoTimeout):
				trial.Status = "fano-timeout"
			default:
				trial.Status = "fano-rejected"
			}
			trial.Error = decodeErr.Error()
			trials = append(trials, trial)
			lastErr = fmt.Errorf("block size %d jitter %+d Fano decode: %w", block.BlockSize, jitter, decodeErr)
			lastResult = decoded
			lastDemodulated = demodulated
			lastBlock = block.BlockSize
		}
	}
	if lastErr == nil {
		lastErr = errors.New("no noncoherent demodulation block/jitter trials were configured")
	}
	return lastResult, lastDemodulated, lastBlock, 0, trials, lastErr
}

func findDuplicateFineSync(existing []FineSync, candidate FineSync, options DecoderOptions) (FineSync, bool) {
	for _, prior := range existing {
		// These strict limits match wsprd.c's same-peak test after refinement.
		if absInt(prior.StartSample-candidate.StartSample) < options.DuplicateStartSamples &&
			math.Abs(prior.FrequencyOffsetHz-candidate.FrequencyOffsetHz) < options.DuplicateFrequencyHz {
			return prior, true
		}
	}
	return FineSync{}, false
}

func isDuplicateDecodedSignal(existing []DecodedSignal, candidateMessage wspr.DecodedMessage, candidate FineSync) bool {
	// wsprd suppresses output rows for the same callsign when the decoded
	// frequencies differ by less than 4 Hz. The signal has already been
	// subtracted before this output-only duplicate test.
	if candidateMessage.Callsign == "" {
		return false
	}
	for _, prior := range existing {
		if prior.Message.Callsign == candidateMessage.Callsign &&
			math.Abs(prior.Fine.FrequencyOffsetHz-candidate.FrequencyOffsetHz) < 4.0 {
			return true
		}
	}
	return false
}

func absInt(value int) int {
	if value < 0 {
		return -value
	}
	return value
}
