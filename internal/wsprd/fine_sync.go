// SPDX-License-Identifier: GPL-3.0-or-later
package wsprd

import (
	"errors"
	"fmt"
	"math"

	"github.com/petrvsrex/glenda-wspr/internal/wspr"
)

const (
	wsprdSymbolCount       = 162
	wsprdSymbolSamples     = 256
	wsprdToneSpacingHz     = float64(WSPR2BasebandSampleRate) / wsprdSymbolSamples
	wsprdCoarseLagRadius   = 128
	wsprdCoarseLagStep     = 64
	wsprdFineLagRadius     = 32
	wsprdFineLagStep       = 8
	wsprdCoarseFreqRange   = 2.0
	wsprdCoarseFreqStep    = 0.25
	wsprdFineFreqRange     = 2.0
	wsprdFineFreqStep      = 0.05
	wsprdDriftSearchRange  = 0.5
	wsprdMinSyncForFine    = 0.10
	wsprdDefaultSymbolFact = 50.0
)

// FineSyncOptions controls the two-stage refinement used by the Go wsprd
// receiver after the coarse spectrogram search. Defaults follow the wsprd
// sequence: coarse lag +/-128/64, coarse frequency +/-2/0.25 Hz, drift +/-0.5
// Hz, then (when sync exceeds 0.10) fine lag +/-32/8 and frequency +/-2/0.05 Hz.
// The 8-sample fine-time step is deliberately denser than upstream's 16.
type FineSyncOptions struct {
	CoarseTimeSearchRadiusSamples int
	CoarseTimeSearchStepSamples   int
	CoarseFrequencySearchRangeHz  float64
	CoarseFrequencySearchStepHz   float64
	DriftSearchRangeHz            float64
	MinSyncForFineSearch          float64
	FineTimeSearchRadiusSamples   int
	FineTimeSearchStepSamples     int
	FineFrequencySearchRangeHz    float64
	FineFrequencySearchStepHz     float64
}

// DefaultFineSyncOptions returns the default refinement search grid used by the Go wsprd-compatible decoder.
func DefaultFineSyncOptions() FineSyncOptions {
	return FineSyncOptions{
		CoarseTimeSearchRadiusSamples: wsprdCoarseLagRadius,
		CoarseTimeSearchStepSamples:   wsprdCoarseLagStep,
		CoarseFrequencySearchRangeHz:  wsprdCoarseFreqRange,
		CoarseFrequencySearchStepHz:   wsprdCoarseFreqStep,
		DriftSearchRangeHz:            wsprdDriftSearchRange,
		MinSyncForFineSearch:          wsprdMinSyncForFine,
		FineTimeSearchRadiusSamples:   wsprdFineLagRadius,
		FineTimeSearchStepSamples:     wsprdFineLagStep,
		FineFrequencySearchRangeHz:    wsprdFineFreqRange,
		FineFrequencySearchStepHz:     wsprdFineFreqStep,
	}
}

// FineSync is the refined timing, frequency and drift estimate for one coarse
// candidate. StartSample is the offset, in 375-Hz baseband samples, of the
// first WSPR symbol relative to the beginning of the recording.
type FineSync struct {
	CandidateIndex    int        `json:"candidate_index"`
	Candidate         Candidate  `json:"candidate"`
	Coarse            CoarseSync `json:"coarse"`
	StartSample       int        `json:"start_sample"`
	TimeOffsetSeconds float64    `json:"time_offset_seconds"`
	FrequencyOffsetHz float64    `json:"frequency_offset_hz"`
	DriftHz           float64    `json:"drift_hz"`
	Sync              float64    `json:"sync"`
	FineSearchApplied bool       `json:"fine_search_applied"`
}

// FindFineSync refines a coarse synchronization result using complex
// baseband samples. It follows wsprd's sequence: coarse timing, coarse
// frequency, +/-0.5-Hz drift trials, then (when sync > 0.10) fine timing and
// fine frequency searches. See sync_and_demodulate() and its call sites in
// upstream lib/wsprd/wsprd.c.
func FindFineSync(baseband []complex64, coarse CoarseSync, options FineSyncOptions) (FineSync, error) {
	return findFineSyncWithWorkspace(baseband, coarse, options, nil)
}

func findFineSyncWithWorkspace(baseband []complex64, coarse CoarseSync, options FineSyncOptions, oscillators []toneOscillator) (FineSync, error) {
	if len(baseband) == 0 {
		return FineSync{}, errors.New("fine synchronization requires baseband samples")
	}
	if err := validateFineSyncOptions(options); err != nil {
		return FineSync{}, err
	}
	if !finite(coarse.FrequencyOffsetHz) || !finite(coarse.TimeOffsetSeconds) || !finite(coarse.Sync) || !finite(float64(coarse.DriftHz)) {
		return FineSync{}, errors.New("coarse synchronization contains non-finite values")
	}
	maxFrequencyRange := math.Max(options.CoarseFrequencySearchRangeHz, options.FineFrequencySearchRangeHz)
	if math.Abs(coarse.FrequencyOffsetHz)+maxFrequencyRange >= float64(WSPR2BasebandSampleRate)/2 {
		return FineSync{}, errors.New("fine frequency search would leave the baseband range")
	}

	if len(oscillators) < wsprdSymbolCount*4 {
		oscillators = make([]toneOscillator, wsprdSymbolCount*4)
	}

	result := FineSync{
		CandidateIndex:    coarse.CandidateIndex,
		Candidate:         coarse.Candidate,
		Coarse:            coarse,
		StartSample:       coarse.StartOffsetSamples,
		TimeOffsetSeconds: float64(coarse.StartOffsetSamples)/WSPR2BasebandSampleRate - 2.0,
		// wsprd stores both estimates in float variables. Round at the same
		// boundary rather than carrying extra precision from the Go search.
		FrequencyOffsetHz: float64(float32(coarse.FrequencyOffsetHz)),
		DriftHz:           float64(float32(coarse.DriftHz)),
		Sync:              -math.MaxFloat64,
	}

	// First, refine time with frequency and drift held fixed (wsprd mode 0).
	bestLag, bestSync, err := searchTimeLags(
		baseband, oscillators,
		result.StartSample,
		options.CoarseTimeSearchRadiusSamples,
		options.CoarseTimeSearchStepSamples,
		result.FrequencyOffsetHz,
		result.DriftHz,
	)
	if err != nil {
		return FineSync{}, err
	}
	result.StartSample, result.Sync = bestLag, bestSync

	// Next, refine frequency at the selected time (wsprd mode 1).
	result.FrequencyOffsetHz, result.Sync, err = searchFrequencies(
		baseband, oscillators,
		result.StartSample,
		result.FrequencyOffsetHz,
		options.CoarseFrequencySearchRangeHz,
		options.CoarseFrequencySearchStepHz,
		result.DriftHz,
	)
	if err != nil {
		return FineSync{}, err
	}

	// Upstream tests drift+0.5 first, then drift-0.5, retaining the positive
	// trial when both improve equally. Preserve that selection order.
	if options.DriftSearchRangeHz > 0 {
		positiveDrift := float64(float32(float32(result.DriftHz) + float32(options.DriftSearchRangeHz)))
		positiveScore, scoreErr := scoreAt(baseband, oscillators, result.StartSample, result.FrequencyOffsetHz, positiveDrift)
		if scoreErr != nil {
			return FineSync{}, scoreErr
		}
		negativeDrift := float64(float32(float32(result.DriftHz) - float32(options.DriftSearchRangeHz)))
		negativeScore, scoreErr := scoreAt(baseband, oscillators, result.StartSample, result.FrequencyOffsetHz, negativeDrift)
		if scoreErr != nil {
			return FineSync{}, scoreErr
		}
		if positiveScore > result.Sync {
			result.DriftHz = positiveDrift
			result.Sync = positiveScore
		} else if negativeScore > result.Sync {
			result.DriftHz = negativeDrift
			result.Sync = negativeScore
		}
	}

	// The upstream fine-grid search is conditional on minsync1 (default 0.10).
	if float32(result.Sync) > float32(options.MinSyncForFineSearch) {
		bestLag, bestSync, err = searchTimeLags(
			baseband, oscillators,
			result.StartSample,
			options.FineTimeSearchRadiusSamples,
			options.FineTimeSearchStepSamples,
			result.FrequencyOffsetHz,
			result.DriftHz,
		)
		if err != nil {
			return FineSync{}, err
		}
		result.StartSample, result.Sync = bestLag, bestSync

		result.FrequencyOffsetHz, result.Sync, err = searchFrequencies(
			baseband, oscillators,
			result.StartSample,
			result.FrequencyOffsetHz,
			options.FineFrequencySearchRangeHz,
			options.FineFrequencySearchStepHz,
			result.DriftHz,
		)
		if err != nil {
			return FineSync{}, err
		}
		result.FineSearchApplied = true
	}

	result.TimeOffsetSeconds = float64(result.StartSample)/WSPR2BasebandSampleRate - 2.0
	return result, nil
}

func searchTimeLags(baseband []complex64, oscillators []toneOscillator, center, radius, step int, frequency, drift float64) (int, float64, error) {
	fillToneOscillators(oscillators, frequency, drift)
	bestLag := center
	bestScore := -math.MaxFloat64
	for lag := center - radius; lag <= center+radius; lag += step {
		score, err := syncScoreAtLag(baseband, lag, oscillators)
		if err != nil {
			return 0, 0, err
		}
		if score > bestScore {
			bestLag, bestScore = lag, score
		}
	}
	if bestScore == -math.MaxFloat64 {
		return 0, 0, errors.New("no usable signal energy during fine time search")
	}
	return bestLag, bestScore, nil
}

func searchFrequencies(baseband []complex64, oscillators []toneOscillator, lag int, center, radius, step, drift float64) (float64, float64, error) {
	steps := int(math.Round(radius / step))
	// f1, fstep and f1+ifreq*fstep are float in wsprd.
	center32, step32 := float32(center), float32(step)
	bestFrequency := center32
	bestScore := float32(-math.MaxFloat32)
	for offset := -steps; offset <= steps; offset++ {
		frequency := center32 + float32(offset)*step32
		fillToneOscillators(oscillators, float64(frequency), drift)
		score, err := syncScoreAtLag(baseband, lag, oscillators)
		if err != nil {
			return 0, 0, err
		}
		if float32(score) > bestScore {
			bestFrequency, bestScore = frequency, float32(score)
		}
	}
	if bestScore == -math.MaxFloat32 {
		return 0, 0, errors.New("no usable signal energy during fine frequency search")
	}
	return float64(bestFrequency), float64(bestScore), nil
}

func scoreAt(baseband []complex64, oscillators []toneOscillator, lag int, frequency, drift float64) (float64, error) {
	fillToneOscillators(oscillators, frequency, drift)
	return syncScoreAtLag(baseband, lag, oscillators)
}

// toneOscillator stores the locally generated complex sinusoid for one
// symbol/tone. Oscillator tables and correlator accumulation use float32,
// matching wsprd's single-precision sync and demodulation arithmetic.
type toneOscillator struct {
	cos    [wsprdSymbolSamples]float32
	sin    [wsprdSymbolSamples]float32
	endCos float32
	endSin float32
}

func fillToneOscillators(table []toneOscillator, frequency, drift float64) {
	// wsprd keeps f0, drift, df, phase increments and the oscillator
	// recurrence in float. The drift expression contains double constants in
	// C, then rounds back to float when assigned to fp.
	f0 := float32(frequency)
	drift0 := float32(drift)
	pi := float32(math.Pi)
	dt := float32(1.0 / float64(WSPR2BasebandSampleRate))
	df := float32(float64(WSPR2BasebandSampleRate) / float64(wsprdSymbolSamples))
	df15 := float32(float64(df) * 1.5)
	df05 := float32(float64(df) * 0.5)
	twopidt := float32(2) * pi * dt

	var previousFP float32
	for symbol := 0; symbol < wsprdSymbolCount; symbol++ {
		fp := float32(float64(f0) + (float64(drift0)/2.0)*(float64(symbol)-81.0)/81.0)
		if symbol > 0 && fp == previousFP {
			copy(table[symbol*4:(symbol+1)*4], table[(symbol-1)*4:symbol*4])
			continue
		}
		previousFP = fp

		deltas := [4]float32{
			twopidt * (fp - df15),
			twopidt * (fp - df05),
			twopidt * (fp + df05),
			twopidt * (fp + df15),
		}
		for tone, delta := range deltas {
			entry := &table[symbol*4+tone]
			cdelta := float32(math.Cos(float64(delta)))
			sdelta := float32(math.Sin(float64(delta)))
			c, s := float32(1), float32(0)
			for sample := 0; sample < wsprdSymbolSamples; sample++ {
				entry.cos[sample] = c
				entry.sin[sample] = s
				nextC := c*cdelta - s*sdelta
				nextS := c*sdelta + s*cdelta
				c, s = nextC, nextS
			}
			// C computes c[256]/s[256] after filling samples 0..255.
			entry.endCos = c
			entry.endSin = s
		}
	}
}

func syncScoreAtLag(baseband []complex64, lag int, oscillators []toneOscillator) (float64, error) {
	if len(oscillators) != wsprdSymbolCount*4 {
		return 0, errors.New("invalid tone oscillator table")
	}
	syncBits := wspr.SyncSequence()
	var signedEnergy, totalAmplitude float32
	for symbol := 0; symbol < wsprdSymbolCount; symbol++ {
		osc0 := &oscillators[symbol*4+0]
		osc1 := &oscillators[symbol*4+1]
		osc2 := &oscillators[symbol*4+2]
		osc3 := &oscillators[symbol*4+3]

		var re0, im0 float32
		var re1, im1 float32
		var re2, im2 float32
		var re3, im3 float32

		symbolStart := lag + symbol*wsprdSymbolSamples
		for sample := 0; sample < wsprdSymbolSamples; sample++ {
			index := symbolStart + sample
			if index <= 0 || index >= len(baseband) {
				continue
			}

			x := baseband[index]
			xr, xi := real(x), imag(x)

			c, s := osc0.cos[sample], osc0.sin[sample]
			re0 += xr*c + xi*s
			im0 += xi*c - xr*s

			c, s = osc1.cos[sample], osc1.sin[sample]
			re1 += xr*c + xi*s
			im1 += xi*c - xr*s

			c, s = osc2.cos[sample], osc2.sin[sample]
			re2 += xr*c + xi*s
			im2 += xi*c - xr*s

			c, s = osc3.cos[sample], osc3.sin[sample]
			re3 += xr*c + xi*s
			im3 += xi*c - xr*s
		}

		var powers [4]float32
		powers[0] = float32(math.Sqrt(float64(re0*re0 + im0*im0)))
		powers[1] = float32(math.Sqrt(float64(re1*re1 + im1*im1)))
		powers[2] = float32(math.Sqrt(float64(re2*re2 + im2*im2)))
		powers[3] = float32(math.Sqrt(float64(re3*re3 + im3*im3)))

		contrast := (powers[1] + powers[3]) - (powers[0] + powers[2])
		if syncBits[symbol] == 1 {
			signedEnergy += contrast
		} else {
			signedEnergy -= contrast
		}
		totalAmplitude += powers[0] + powers[1] + powers[2] + powers[3]
	}
	if totalAmplitude <= 0 || !finite(float64(totalAmplitude)) {
		// A lag may fall completely outside a partial recording. Treat that
		// hypothesis as unusable and allow the remaining lag grid to continue.
		return -math.MaxFloat64, nil
	}
	return float64(signedEnergy / totalAmplitude), nil
}

func validateFineSyncOptions(options FineSyncOptions) error {
	for _, item := range []struct {
		name   string
		radius int
		step   int
	}{
		{"coarse time", options.CoarseTimeSearchRadiusSamples, options.CoarseTimeSearchStepSamples},
		{"fine time", options.FineTimeSearchRadiusSamples, options.FineTimeSearchStepSamples},
	} {
		if item.radius < 0 || item.radius > 4096 {
			return fmt.Errorf("%s search radius must be between 0 and 4096 samples", item.name)
		}
		if item.step < 1 || item.step > 256 {
			return fmt.Errorf("%s search step must be between 1 and 256 samples", item.name)
		}
	}
	for _, item := range []struct {
		name    string
		rangeHz float64
		stepHz  float64
	}{
		{"coarse frequency", options.CoarseFrequencySearchRangeHz, options.CoarseFrequencySearchStepHz},
		{"fine frequency", options.FineFrequencySearchRangeHz, options.FineFrequencySearchStepHz},
	} {
		if !finite(item.rangeHz) || item.rangeHz < 0 || item.rangeHz > 20 {
			return fmt.Errorf("%s search range must be between 0 and 20 Hz", item.name)
		}
		if !finite(item.stepHz) || item.stepHz <= 0 || item.stepHz > 5 {
			return fmt.Errorf("%s search step must be greater than 0 and at most 5 Hz", item.name)
		}
		if math.Abs(item.rangeHz/item.stepHz-math.Round(item.rangeHz/item.stepHz)) > 1e-9 {
			return fmt.Errorf("%s search range must be divisible by its step", item.name)
		}
	}
	if !finite(options.DriftSearchRangeHz) || options.DriftSearchRangeHz < 0 || options.DriftSearchRangeHz > 10 {
		return errors.New("drift search range must be between 0 and 10 Hz")
	}
	if !finite(options.MinSyncForFineSearch) || options.MinSyncForFineSearch < -1 || options.MinSyncForFineSearch > 1 {
		return errors.New("minimum sync for fine search must be between -1 and 1")
	}
	return nil
}

func finite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

// NoncoherentOptions controls the block length and scaling used by
// noncoherent sequence detection. wsprd supports block lengths 1, 2, 3, 6,
// and 9; longer blocks exploit phase coherence across adjacent symbols.
type NoncoherentOptions struct {
	BlockSize    int
	SymbolFactor float64
	BitMetric    bool
}

// DefaultNoncoherentOptions selects single-symbol noncoherent detection. This
// is the conservative first-pass mode; callers can try longer blocks when
// channel phase coherence is sufficient.
func DefaultNoncoherentOptions() NoncoherentOptions {
	return NoncoherentOptions{BlockSize: 1, SymbolFactor: wsprdDefaultSymbolFact}
}

// DemodulatedSymbols contains wsprd-style unsigned soft symbols. Values are
// centred on 128; values above 128 favour encoded bit 1 and values below 128
// favour encoded bit 0. Metrics contains the corresponding normalized signed
// values before byte quantization (positive favours bit 1).
type DemodulatedSymbols struct {
	Values    [wsprdSymbolCount]uint8   `json:"values"`
	Metrics   [wsprdSymbolCount]float64 `json:"metrics"`
	RMS       float64                   `json:"rms"`
	BlockSize int                       `json:"block_size"`
	Sync      float64                   `json:"sync"`
}

type toneResponse struct {
	real float32
	imag float32
}

// NoncoherentSequenceDetection ports wsprd's block sequence detector. It
// evaluates all 2^BlockSize possible data-bit sequences for each block,
// combines the four tone correlators coherently across that block, and derives
// one max-log soft metric per encoded data bit.
func NoncoherentSequenceDetection(baseband []complex64, sync FineSync, options NoncoherentOptions) (DemodulatedSymbols, error) {
	oscillators := make([]toneOscillator, wsprdSymbolCount*4)
	return noncoherentSequenceDetection(baseband, sync, options, oscillators)
}

func noncoherentSequenceDetection(baseband []complex64, sync FineSync, options NoncoherentOptions, oscillators []toneOscillator) (DemodulatedSymbols, error) {
	return noncoherentSequenceDetectionWithWorkspace(baseband, sync, options, oscillators, true)
}

func noncoherentSequenceDetectionPrepared(baseband []complex64, sync FineSync, options NoncoherentOptions, oscillators []toneOscillator) (DemodulatedSymbols, error) {
	return noncoherentSequenceDetectionWithWorkspace(baseband, sync, options, oscillators, false)
}

func noncoherentSequenceDetectionWithWorkspace(baseband []complex64, sync FineSync, options NoncoherentOptions, oscillators []toneOscillator, prepareOscillators bool) (DemodulatedSymbols, error) {
	if len(baseband) == 0 {
		return DemodulatedSymbols{}, errors.New("demodulation requires 375-Hz baseband samples")
	}
	if !validBlockSize(options.BlockSize) {
		return DemodulatedSymbols{}, errors.New("block size must be one of 1, 2, 3, 6, or 9")
	}
	if !finite(options.SymbolFactor) || options.SymbolFactor <= 0 || options.SymbolFactor > 10000 {
		return DemodulatedSymbols{}, errors.New("symbol factor must be finite and between 0 and 10000")
	}
	if !finite(sync.FrequencyOffsetHz) || !finite(sync.DriftHz) || !finite(sync.Sync) {
		return DemodulatedSymbols{}, errors.New("fine synchronization contains non-finite values")
	}
	if math.Abs(sync.FrequencyOffsetHz) >= float64(WSPR2BasebandSampleRate)/2 || math.Abs(sync.DriftHz) > 20 {
		return DemodulatedSymbols{}, errors.New("fine synchronization frequency or drift is outside supported range")
	}
	if sync.StartSample < -wsprdSymbolCount*wsprdSymbolSamples || sync.StartSample > len(baseband) {
		return DemodulatedSymbols{}, errors.New("fine synchronization start sample is outside supported range")
	}

	if len(oscillators) != wsprdSymbolCount*4 {
		return DemodulatedSymbols{}, errors.New("invalid tone oscillator workspace")
	}
	if prepareOscillators {
		fillToneOscillators(oscillators, sync.FrequencyOffsetHz, sync.DriftHz)
	}
	var responses [wsprdSymbolCount][4]toneResponse
	for symbol := 0; symbol < wsprdSymbolCount; symbol++ {
		for tone := 0; tone < 4; tone++ {
			osc := &oscillators[symbol*4+tone]
			var response toneResponse
			for sample := 0; sample < wsprdSymbolSamples; sample++ {
				index := sync.StartSample + symbol*wsprdSymbolSamples + sample
				if index <= 0 || index >= len(baseband) {
					continue
				}
				x := baseband[index]
				c, s := osc.cos[sample], osc.sin[sample]
				response.real += real(x)*c + imag(x)*s
				response.imag += imag(x)*c - real(x)*s
			}
			responses[symbol][tone] = response
		}
	}

	syncBits := wspr.SyncSequence()
	blockSize := options.BlockSize
	sequenceCount := 1 << blockSize
	sequencePowers := make([]float32, sequenceCount)
	var soft [wsprdSymbolCount]float32

	for blockStart := 0; blockStart < wsprdSymbolCount; blockStart += blockSize {
		for sequence := 0; sequence < sequenceCount; sequence++ {
			var xi, xq float32
			cm, sm := float32(1), float32(0)
			for offset := 0; offset < blockSize; offset++ {
				bit := (sequence >> (blockSize - 1 - offset)) & 1
				symbol := blockStart + offset
				tone := int(syncBits[symbol]) + 2*bit
				response := responses[symbol][tone]
				xi += response.real*cm + response.imag*sm
				xq += response.imag*cm - response.real*sm
				osc := &oscillators[symbol*4+tone]
				cm, sm = osc.endCos*cm-osc.endSin*sm,
					osc.endSin*cm+osc.endCos*sm
			}
			power := xi*xi + xq*xq
			sequencePowers[sequence] = float32(math.Sqrt(float64(power)))
		}

		for offset := 0; offset < blockSize; offset++ {
			mask := 1 << (blockSize - 1 - offset)
			var maxOne, maxZero float32
			for sequence, power := range sequencePowers {
				if sequence&mask != 0 {
					if power > maxOne {
						maxOne = power
					}
				} else if power > maxZero {
					maxZero = power
				}
			}
			metric := maxOne - maxZero
			if options.BitMetric {
				denominator := maxOne
				if maxZero > denominator {
					denominator = maxZero
				}
				if denominator > 0 {
					metric /= denominator
				}
			}
			soft[blockStart+offset] = metric
		}
	}

	// wsprd accumulates fsum and f2sum in float variables. Its 162.0
	// divisor is a double literal, so each expression is evaluated in double
	// and rounded back into the float accumulator on assignment.
	var mean, meanSquare float32
	for _, metric := range soft {
		mean = float32(float64(mean) + float64(metric)/162.0)
		meanSquare = float32(float64(meanSquare) + float64(metric)*float64(metric)/162.0)
	}
	variance := meanSquare - mean*mean
	if variance <= 1e-20 || !finite(float64(variance)) {
		return DemodulatedSymbols{}, errors.New("soft-symbol variance is zero or invalid")
	}
	scale := float32(math.Sqrt(float64(variance)))
	result := DemodulatedSymbols{BlockSize: blockSize, Sync: sync.Sync}
	var sumSquares float32
	symbolFactor := float32(options.SymbolFactor)
	for i, metric := range soft {
		normalized := metric / scale
		result.Metrics[i] = float64(normalized)
		value := symbolFactor * normalized
		if value > 127 {
			value = 127
		} else if value < -128 {
			value = -128
		}
		// Match symbols[i] = fsymb[i] + 128 followed by conversion to
		// unsigned char: the addition occurs in float before truncation.
		encoded := int(value + 128)
		result.Values[i] = uint8(encoded)
		quantizedSoft := int(result.Values[i]) - 128
		sumSquares += float32(quantizedSoft * quantizedSoft)
	}
	// The main wsprd loop computes RMS from the quantized byte symbols.
	rms := float32(math.Sqrt(float64(sumSquares) / 162.0))
	result.RMS = float64(rms)
	return result, nil
}

func validBlockSize(size int) bool {
	switch size {
	case 1, 2, 3, 6, 9:
		return true
	default:
		return false
	}
}

// FanoLLR converts wsprd-style soft symbols to log-likelihood-like values
// accepted by wspr.FanoDecodeSoft. Positive values favour encoded bit zero.
func (symbols DemodulatedSymbols) FanoLLR() [wsprdSymbolCount]float64 {
	var llr [wsprdSymbolCount]float64
	for i, metric := range symbols.Metrics {
		llr[i] = -metric
	}
	return llr
}
