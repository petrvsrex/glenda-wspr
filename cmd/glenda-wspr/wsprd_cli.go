// SPDX-License-Identifier: GPL-3.0-or-later
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"time"

	"github.com/petrvsrex/glenda-wspr/internal/wav"
	"github.com/petrvsrex/glenda-wspr/internal/wsprd"
)

// wsprdDecoderReport is the stable CLI/benchmark representation of the native
// decoder. Candidate entries correspond to fine-sync/FEC attempts; pass
// counters separately report the full spectral acquisition counts.
type wsprdDecoderReport struct {
	Decoder           string                  `json:"decoder"`
	Input             string                  `json:"input"`
	DurationSeconds   float64                 `json:"duration_seconds"`
	AudioSampleRate   int                     `json:"audio_sample_rate"`
	ChannelCenterHz   float64                 `json:"channel_center_hz"`
	MaxCandidates     int                     `json:"max_candidates"`
	MaxFineCandidates int                     `json:"max_fine_candidates"`
	MaxPasses          int                     `json:"max_passes"`
	FanoMaxCyclesPerBit uint32                  `json:"fano_max_cycles_per_bit"`
	BlockSizes        []int                   `json:"block_sizes"`
	JitterOffsets     []int                   `json:"jitter_offsets"`
	SymbolFactor      float64                 `json:"symbol_factor"`
	BitMetric         bool                    `json:"bit_metric"`
	Wideband          bool                    `json:"wideband"`
	MoreCandidates    bool                    `json:"more_candidates"`
	CandidateCount    int                     `json:"candidate_count"`
	RefinedCandidates int                     `json:"refined_candidates"`
	DecodedCount      int                     `json:"decoded_count"`
	ElapsedSeconds    float64                 `json:"elapsed_seconds"`
	Candidates        []wsprdCandidateReport  `json:"candidates"`
	Passes            []wsprd.DecodePassStats `json:"passes"`
}

// wsprdCandidateReport intentionally shares the key fields consumed by the
// existing reference-comparison script, while retaining wsprd-specific data.
type wsprdCandidateReport struct {
	Index                 int                           `json:"index"`
	Pass                  int                           `json:"pass"`
	CandidateIndex        int                           `json:"candidate_index"`
	QualityRank           int                           `json:"quality_rank"`
	QualityScore          float64                       `json:"quality_score"`
	SearchRank            float64                       `json:"search_rank"`
	StartSeconds          float64                       `json:"start_seconds"`
	StartSample           int                           `json:"start_sample"`
	CenterHz              float64                       `json:"center_hz"`
	CoarseCenterHz        float64                       `json:"coarse_center_hz"`
	FrequencyShiftHz      float64                       `json:"frequency_shift_hz"`
	DriftHz               float64                       `json:"drift_hz"`
	Refined               bool                          `json:"refined"`
	FineSearchApplied     bool                          `json:"fine_search_applied"`
	FineSyncScore         float64                       `json:"fine_sync_score"`
	CoarseSyncScore       float64                       `json:"coarse_sync_score"`
	CoarseStartSample      int                           `json:"coarse_start_sample"`
	CoarseTimeOffsetSeconds float64                     `json:"coarse_time_offset_seconds"`
	CoarseFrequencyOffsetHz float64                     `json:"coarse_frequency_offset_hz"`
	CoarseDriftHz          float64                       `json:"coarse_drift_hz"`
	CoarseValidSymbols     int                           `json:"coarse_valid_symbols"`
	BlockSize             int                           `json:"block_size,omitempty"`
	SelectedJitterSamples int                           `json:"selected_jitter_samples,omitempty"`
	SoftSymbolRMS         float64                       `json:"soft_symbol_rms,omitempty"`
	BlockTrials           []wsprd.BlockDecodeTrial      `json:"block_trials,omitempty"`
	FineSyncAttempted     bool                          `json:"fine_sync_attempted"`
	AttemptStatus         string                        `json:"attempt_status"`
	FECStatus             string                        `json:"fec_status"`
	FECError              string                        `json:"fec_error,omitempty"`
	FanoCompleted         bool                          `json:"fano_completed"`
	FanoPathMetric        *int                          `json:"fano_path_metric"`
	FanoMetricPerInputBit *float64                      `json:"fano_metric_per_input_bit"`
	FanoCycles            uint32                        `json:"fano_cycles,omitempty"`
	FanoMaxProgress       int                           `json:"fano_max_progress,omitempty"`
	Subtraction           *wsprd.SignalSubtractionStats `json:"subtraction,omitempty"`
	SubtractionError      string                        `json:"subtraction_error,omitempty"`
	Message               *messageReport                `json:"message,omitempty"`
}

type decoderComparisonReport struct {
	Decoder string             `json:"decoder"`
	Input   string             `json:"input"`
	Legacy  searchReport       `json:"legacy"`
	WSPR    wsprdDecoderReport `json:"wsprd"`
}

func makeWSPRDecoderOptions(maxCandidates, maxFineCandidates, maxPasses int, wideband, moreCandidates bool, maxFanoCyclesPerBit uint) (wsprd.DecoderOptions, error) {
	if maxCandidates < 1 || maxCandidates > wsprd.WSPR2MaximumAcquisitionCandidates {
		return wsprd.DecoderOptions{}, fmt.Errorf("-wsprd-candidates must be between 1 and %d", wsprd.WSPR2MaximumAcquisitionCandidates)
	}
	if maxFineCandidates < 1 || maxFineCandidates > wsprd.WSPR2MaximumAcquisitionCandidates {
		return wsprd.DecoderOptions{}, fmt.Errorf("-wsprd-max-fine-candidates must be between 1 and %d", wsprd.WSPR2MaximumAcquisitionCandidates)
	}
	if maxPasses < 1 || maxPasses > 5 {
		return wsprd.DecoderOptions{}, errors.New("-wsprd-passes must be between 1 and 5")
	}
	maxAllowedFanoCycles := uint((^uint32(0) - 2) / 81)
	if maxFanoCyclesPerBit == 0 || maxFanoCyclesPerBit > maxAllowedFanoCycles {
		return wsprd.DecoderOptions{}, fmt.Errorf("-wsprd-fano-max-cycles-per-bit must be between 1 and %d", maxAllowedFanoCycles)
	}

	options := wsprd.DefaultDecoderOptions()
	if wideband {
		options.Candidates = wsprd.WidebandCandidateOptions()
	}
	options.Candidates.MaxCandidates = maxCandidates
	options.Candidates.MoreCandidates = moreCandidates
	options.MaxFineCandidates = maxFineCandidates
	options.MaxPasses = maxPasses
	options.Fano.MaxCyclesPerBit = uint32(maxFanoCyclesPerBit)
	return options, nil
}

func buildWSPRDecoderReport(filename string, options wsprd.DecoderOptions) (wsprdDecoderReport, error) {
	started := time.Now()
	data, err := os.ReadFile(filename)
	if err != nil {
		return wsprdDecoderReport{}, fmt.Errorf("read %q: %w", filename, err)
	}
	wavRate, wavSamples, err := readWSPRDuration(data)
	if err != nil {
		return wsprdDecoderReport{}, err
	}
	result, err := wsprd.DecodeWSPR2PCM16(wavSamples, wavRate, options)
	if err != nil {
		return wsprdDecoderReport{}, fmt.Errorf("native wsprd decode: %w", err)
	}
	elapsed := time.Since(started).Seconds()

	normalized := options
	// DecodeWSPR2 applies defaults to zero-valued options internally. The CLI
	// always passes DefaultDecoderOptions-derived values, so these fields are
	// explicit and safe to report here.
	report := wsprdDecoderReport{
		Decoder:           "wsprd",
		Input:             filename,
		AudioSampleRate:   wsprd.WSPR2AudioSampleRate,
		ChannelCenterHz:   wsprd.WSPR2AudioCenterHz,
		MaxCandidates:     normalized.Candidates.MaxCandidates,
		MaxFineCandidates: normalized.MaxFineCandidates,
		MaxPasses:          normalized.MaxPasses,
		FanoMaxCyclesPerBit: normalized.Fano.MaxCyclesPerBit,
		BlockSizes:        append([]int(nil), normalized.BlockSizes...),
		JitterOffsets:     append([]int(nil), normalized.JitterOffsets...),
		SymbolFactor:      normalized.SymbolFactor,
		BitMetric:         normalized.BitMetric,
		Wideband:          normalized.Candidates.MinOffsetHz <= -150 && normalized.Candidates.MaxOffsetHz >= 150,
		MoreCandidates:    normalized.Candidates.MoreCandidates,
		ElapsedSeconds:    elapsed,
		Candidates:        make([]wsprdCandidateReport, 0, len(result.Attempts)),
		Passes:            result.Passes,
	}
	report.AudioSampleRate = wavRate
	report.DurationSeconds = float64(len(wavSamples)) / float64(wavRate)
	for _, pass := range result.Passes {
		report.CandidateCount += pass.CandidatesAcquired
		report.RefinedCandidates += pass.FineSynchronized
	}
	report.DecodedCount = len(result.Messages)

	type signalKey struct{ pass, candidate int }
	decodedSignals := make(map[signalKey]wsprd.DecodedSignal, len(result.Messages))
	for _, signal := range result.Messages {
		decodedSignals[signalKey{pass: signal.Pass, candidate: signal.Fine.CandidateIndex}] = signal
	}

	for index, attempt := range result.Attempts {
		fineWasAttempted := attempt.FineSyncAttempted && attempt.Status != "fine-sync-error"
		frequencyOffset := attempt.Candidate.FrequencyOffsetHz
		startSample := 0
		drift := 0.0
		fineScore := 0.0
		if fineWasAttempted {
			frequencyOffset = attempt.FrequencyOffsetHz
			startSample = attempt.StartSample
			drift = attempt.DriftHz
			fineScore = attempt.FineSync
		}
		message := (*messageReport)(nil)
		fecStatus := "rejected"
		if attempt.Message != nil {
			message = &messageReport{
				Type:       attempt.Message.Type,
				Callsign:   attempt.Message.Callsign,
				Locator:    attempt.Message.Locator,
				PowerDBm:   attempt.Message.PowerDBm,
				CallHash15: attempt.Message.CallHash15,
			}
		}
		if message != nil {
			// A valid payload remains a successful FEC result even when the
			// message limit prevents it from entering the accepted-message list.
			if attempt.Status == "duplicate-message" {
				fecStatus = "duplicate"
			} else {
				fecStatus = "unconfirmed"
			}
		}
		var fanoMetric *int
		var fanoPerBit *float64
		fanoCompleted := attempt.FanoCompleted
		if attempt.FanoCycles > 0 {
			metric := attempt.FanoMetric
			perBit := float64(metric) / 81.0
			fanoMetric = &metric
			fanoPerBit = &perBit
		}
		quality := 0.0
		if fineWasAttempted && finiteCLI(fineScore) {
			// FineSync is a coherent correlation metric, not a probability.
			// Keep the raw value separate and use only a monotonic bounded score
			// for tie-breaking in the reference benchmark.
			quality = math.Atan(math.Max(0, fineScore)) / (math.Pi / 2)
		}
		if fecStatus == "unconfirmed" {
			quality = 0.75 + 0.25*quality
		}
		candidate := wsprdCandidateReport{
			Index:                 index + 1,
			Pass:                  attempt.Pass,
			CandidateIndex:        attempt.CandidateIndex,
			QualityRank:           index + 1,
			QualityScore:          quality,
			SearchRank:            attempt.Candidate.SignalToNoiseDB,
			StartSeconds:          float64(startSample) / float64(wsprd.WSPR2BasebandSampleRate),
			StartSample:           startSample,
			CenterHz:              wsprd.WSPR2AudioCenterHz + frequencyOffset,
			CoarseCenterHz:        wsprd.WSPR2AudioCenterHz + attempt.Candidate.FrequencyOffsetHz,
			FrequencyShiftHz:      frequencyOffset - attempt.Candidate.FrequencyOffsetHz,
			DriftHz:               drift,
			Refined:               fineWasAttempted,
			FineSearchApplied:     attempt.FineSearchApplied,
			FineSyncScore:         fineScore,
			CoarseSyncScore:       attempt.CoarseSync,
			CoarseStartSample:      attempt.CoarseStartSample,
			CoarseTimeOffsetSeconds: attempt.CoarseTimeOffsetSeconds,
			CoarseFrequencyOffsetHz: attempt.CoarseFrequencyOffsetHz,
			CoarseDriftHz:          attempt.CoarseDriftHz,
			CoarseValidSymbols:     attempt.CoarseValidSymbols,
			BlockSize:             attempt.BlockSize,
			SelectedJitterSamples: attempt.SelectedJitterSamples,
			SoftSymbolRMS:         attempt.SoftSymbolRMS,
			BlockTrials:           attempt.BlockTrials,
			FineSyncAttempted:     attempt.FineSyncAttempted,
			AttemptStatus:         attempt.Status,
			Subtraction:           attempt.Subtraction,
			SubtractionError:      attempt.SubtractionError,

			FanoMaxProgress:       attempt.FanoMaxProgress,
			FECStatus:             fecStatus,
			FECError:              attempt.Error,
			FanoCompleted:         fanoCompleted,
			FanoPathMetric:        fanoMetric,
			FanoMetricPerInputBit: fanoPerBit,
			FanoCycles:            attempt.FanoCycles,
			Message:               message,
		}
		if signal, ok := decodedSignals[signalKey{pass: attempt.Pass, candidate: attempt.CandidateIndex}]; ok {
			candidate.FanoMaxProgress = signal.FanoMaxProgress
			candidate.SoftSymbolRMS = signal.SoftSymbolRMS
			candidate.Subtraction = signal.Subtraction
			candidate.SubtractionError = signal.SubtractionError
		}
		report.Candidates = append(report.Candidates, candidate)
	}
	return report, nil
}

func readWSPRDuration(data []byte) (int, []int16, error) {
	reader := bytes.NewReader(data)
	rate, samples, err := wav.ReadPCM16(reader)
	if err != nil {
		return 0, nil, fmt.Errorf("read WSPR WAV metadata: %w", err)
	}
	return int(rate), samples, nil
}

func finiteCLI(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func writeWSPRDecoderReport(report wsprdDecoderReport, jsonOutput bool) error {
	if jsonOutput {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(report)
	}
	fmt.Printf("WAV:                       %s\n", report.Input)
	fmt.Printf("Decoder:                   native wsprd (pure Go)\n")
	fmt.Printf("Duration:                  %.3f seconds\n", report.DurationSeconds)
	fmt.Printf("Audio sample rate:         %d Hz\n", report.AudioSampleRate)
	fmt.Printf("Channel centre:            %.1f Hz\n", report.ChannelCenterHz)
	fmt.Printf("Acquisition candidates:    %d (limit %d)\n", report.CandidateCount, report.MaxCandidates)
	fmt.Printf("Fine-sync evaluations:     %d (limit %d per pass)\n", report.RefinedCandidates, report.MaxFineCandidates)
	fmt.Printf("Decode passes:             %d (maximum %d)\n", len(report.Passes), report.MaxPasses)
	fmt.Printf("Fano cycle limit:          %d per input bit (maximum %d iterations)\n", report.FanoMaxCyclesPerBit, uint64(report.FanoMaxCyclesPerBit)*81)
	fmt.Printf("Elapsed:                   %.3f seconds\n", report.ElapsedSeconds)
	for _, pass := range report.Passes {
		fmt.Printf("  Pass %d: drift<=%d Hz fine-drift<=%.1f Hz min-sync=%.2f acquired=%d fine-grid=%d fine=%d attempts=%d block-trials=%d fano=%d fec=%d decoded=%d subtracted=%d",
			pass.Pass+1, pass.CoarseMaxDriftHz, pass.FineDriftRangeHz, pass.MinSyncThreshold,
			pass.CandidatesAcquired, pass.FineGridSearches, pass.FineSynchronized,
			pass.DecodeAttempts, pass.BlockDecodeTrials, pass.FanoDecoded, pass.FECDecoded, pass.Decoded, pass.Subtracted)
		if pass.StopReason != "" {
			fmt.Printf(" stop=%q", pass.StopReason)
		}
		fmt.Println()
	}
	fmt.Printf("Decoded messages:          %d\n", report.DecodedCount)
	for _, item := range report.Candidates {
		if item.FECStatus != "unconfirmed" || item.Message == nil {
			continue
		}
		fmt.Printf("\nMessage %d (pass %d)\n", item.Index, item.Pass+1)
		fmt.Printf("  First symbol:            %.3f s (baseband sample %d)\n", item.StartSeconds, item.StartSample)
		fmt.Printf("  Audio centre frequency:  %.3f Hz\n", item.CenterHz)
		fmt.Printf("  Frequency drift:         %+.3f Hz\n", item.DriftHz)
		fmt.Printf("  Candidate SNR estimate:  %.1f dB\n", item.SearchRank)
		fmt.Printf("  Fine sync metric:        %.3f\n", item.FineSyncScore)
		fmt.Printf("  Block demodulation:      %d symbols\n", item.BlockSize)
		fmt.Printf("  Selected timing jitter:  %+d baseband samples\n", item.SelectedJitterSamples)
		if item.FanoPathMetric != nil {
			fmt.Printf("  Fano path metric:        %d\n", *item.FanoPathMetric)
		}
		fmt.Printf("  WSPR Type:               %d\n", item.Message.Type)
		if item.Message.Type == 3 {
			fmt.Printf("  Callsign hash:           %d (0x%04x)\n", item.Message.CallHash15, item.Message.CallHash15)
		} else {
			fmt.Printf("  Callsign:                %s\n", item.Message.Callsign)
		}
		if item.Message.Locator != "" {
			fmt.Printf("  Locator:                 %s\n", item.Message.Locator)
		}
		fmt.Printf("  Power:                   %d dBm\n", item.Message.PowerDBm)
		fmt.Println("  Classification:          UNCONFIRMED (valid FEC/payload; no external reference match)")
	}
	fmt.Println("\nNote: decoded messages are not externally confirmed until matched against a reference log or independent receiver.")
	return nil
}
