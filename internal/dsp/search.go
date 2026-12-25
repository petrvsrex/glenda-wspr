package dsp

import (
	"errors"
	"fmt"
	"math"
	"sort"
)

const (
	defaultSearchPilotCount = 24
	maxSupportedCandidates  = 200
)

// SearchOptions controls the first-stage WSPR acquisition search.
type SearchOptions struct {
	MinCenterHz   float64
	MaxCenterHz   float64
	TimeStepMS    int
	PilotCount    int
	MaxCandidates int
	MinSyncScore  float64
	MinPeakRatio  float64

	RefineTimeRadiusMS    int
	RefineTimeStepMS      int
	RefineFrequencyRadius float64
	RefineFrequencyStep   float64
	RefinePilotCount      int
	DedupFrequencyHz      float64
	DedupTimeSeconds      float64
}

// DefaultSearchOptions returns the initial Glenda search profile. The centre
// frequency range covers 1300..1700 Hz, with a half-WSPR-bin grid (0.732 Hz)
// and a 100 ms coarse timing step.
func DefaultSearchOptions() SearchOptions {
	return SearchOptions{
		MinCenterHz:           1300,
		MaxCenterHz:           1700,
		TimeStepMS:            100,
		PilotCount:            defaultSearchPilotCount,
		MaxCandidates:         24,
		MinSyncScore:          0.58,
		MinPeakRatio:          1.15,
		RefineTimeRadiusMS:    50,
		RefineTimeStepMS:      25,
		RefineFrequencyRadius: 0.4,
		RefineFrequencyStep:   0.2,
		RefinePilotCount:      24,
		DedupFrequencyHz:      4.5,
		DedupTimeSeconds:      2.0,
	}
}

// SearchCandidate is an acquired signal candidate. StartSample and CenterHz
// contain the refined estimate when Refined is true; CoarseStartSample and
// CoarseCenterHz preserve the initial FFT-grid estimate. FrequencyConsistency
// is the fraction of coarse timing positions that supported this frequency bin.
type SearchCandidate struct {
	StartSample          int
	StartSeconds         float64
	CenterHz             float64
	SyncEnergyScore      float64
	PeakRatio            float64
	HardSyncMatches      int
	MeanToneConfidence   float64
	FrequencyConsistency float64
	FrequencyShiftHz     float64
	Symbols              []byte
	SearchRank           float64
	CoarseStartSample    int
	CoarseCenterHz       float64
	Refined              bool
	RefinementScore      float64
}

// SearchResult describes a scan over all complete 162-symbol windows in a
// WAV recording. Frequency is searched on the natural half-bin FFT grid.
type SearchResult struct {
	Candidates        []SearchCandidate
	TimeOffsetsTried  int
	FrequencyBins     int
	PilotSymbols      int
	FrequencyStepHz   float64
	RefinedCandidates int
}

type scoredBin struct {
	candidate    SearchCandidate
	rank         float64
	supportCount int
}

// SearchWSPR scans a complete recording for WSPR candidates. It uses the
// known sync pattern for coarse FFT acquisition, refines the strongest
// candidates with exact-frequency Goertzel measurements, and hard-demodulates
// them for subsequent soft-decision/FEC decoding by the caller.
func SearchWSPR(samples []int16, sampleRate, samplesPerSymbol int, syncBits [162]byte, opts SearchOptions) (SearchResult, error) {
	if sampleRate <= 0 || samplesPerSymbol <= 0 {
		return SearchResult{}, errors.New("sample rate and samples per symbol must be positive")
	}
	if samplesPerSymbol&(samplesPerSymbol-1) != 0 {
		return SearchResult{}, errors.New("samples per symbol must be a power of two")
	}
	if math.IsNaN(opts.MinCenterHz) || math.IsInf(opts.MinCenterHz, 0) ||
		math.IsNaN(opts.MaxCenterHz) || math.IsInf(opts.MaxCenterHz, 0) ||
		opts.MinCenterHz <= 0 || opts.MaxCenterHz <= opts.MinCenterHz {
		return SearchResult{}, errors.New("invalid centre-frequency search range")
	}
	if opts.TimeStepMS <= 0 {
		return SearchResult{}, errors.New("timing step must be positive")
	}
	if opts.PilotCount < 8 || opts.PilotCount > 162 {
		return SearchResult{}, errors.New("pilot count must be between 8 and 162")
	}
	if opts.MaxCandidates <= 0 || opts.MaxCandidates > maxSupportedCandidates {
		return SearchResult{}, fmt.Errorf("maximum candidates must be between 1 and %d", maxSupportedCandidates)
	}
	if opts.MinSyncScore <= 0 || opts.MinSyncScore >= 1 {
		return SearchResult{}, errors.New("minimum sync score must be between 0 and 1")
	}
	if opts.MinPeakRatio <= 0 {
		return SearchResult{}, errors.New("minimum peak ratio must be positive")
	}
	if opts.RefineTimeRadiusMS < 0 || opts.RefineTimeStepMS <= 0 ||
		math.IsNaN(opts.RefineFrequencyRadius) || math.IsInf(opts.RefineFrequencyRadius, 0) || opts.RefineFrequencyRadius < 0 ||
		math.IsNaN(opts.RefineFrequencyStep) || math.IsInf(opts.RefineFrequencyStep, 0) || opts.RefineFrequencyStep <= 0 ||
		opts.RefinePilotCount < 8 || opts.RefinePilotCount > 162 {
		return SearchResult{}, errors.New("invalid candidate refinement options")
	}
	if math.IsNaN(opts.DedupFrequencyHz) || math.IsInf(opts.DedupFrequencyHz, 0) || opts.DedupFrequencyHz <= 0 ||
		math.IsNaN(opts.DedupTimeSeconds) || math.IsInf(opts.DedupTimeSeconds, 0) || opts.DedupTimeSeconds <= 0 {
		return SearchResult{}, errors.New("candidate de-duplication tolerances must be positive and finite")
	}

	messageSamples := 162 * samplesPerSymbol
	if len(samples) < messageSamples {
		return SearchResult{}, fmt.Errorf("recording has %d samples; at least %d are required for one complete WSPR transmission", len(samples), messageSamples)
	}

	fftSize := 2 * samplesPerSymbol
	plan, err := newFFTPlan(fftSize)
	if err != nil {
		return SearchResult{}, err
	}
	binWidth := float64(sampleRate) / float64(fftSize)
	firstBin := int(math.Ceil(opts.MinCenterHz / binWidth))
	lastBin := int(math.Floor(opts.MaxCenterHz / binWidth))
	if firstBin < 4 {
		firstBin = 4
	}
	if lastBin+4 >= fftSize/2 {
		lastBin = fftSize/2 - 5
	}
	if lastBin < firstBin {
		return SearchResult{}, errors.New("frequency range contains no usable FFT bins")
	}
	frequencyCount := lastBin - firstBin + 1

	pilotIndices := make([]int, opts.PilotCount)
	for i := range pilotIndices {
		pilotIndices[i] = i * 161 / (opts.PilotCount - 1)
	}

	timeStepSamples := int(math.Round(float64(sampleRate) * float64(opts.TimeStepMS) / 1000))
	if timeStepSamples < 1 {
		return SearchResult{}, errors.New("timing step is smaller than one sample")
	}
	maxStart := len(samples) - messageSamples
	startPositions := make([]int, 0, maxStart/timeStepSamples+2)
	for start := 0; start <= maxStart; start += timeStepSamples {
		startPositions = append(startPositions, start)
	}
	if len(startPositions) == 0 || startPositions[len(startPositions)-1] != maxStart {
		startPositions = append(startPositions, maxStart)
	}

	bestByFrequency := make([]scoredBin, frequencyCount)
	fftBuffer := make([]complex128, fftSize)
	goodPower := make([]float64, frequencyCount)
	totalPower := make([]float64, frequencyCount)
	strengths := make([]float64, frequencyCount)
	strengthScratch := make([]float64, frequencyCount)

	for _, start := range startPositions {
		for i := range goodPower {
			goodPower[i] = 0
			totalPower[i] = 0
		}
		for _, symbolIndex := range pilotIndices {
			segmentStart := start + symbolIndex*samplesPerSymbol
			for i := range fftBuffer {
				fftBuffer[i] = 0
			}
			for i, sample := range samples[segmentStart : segmentStart+samplesPerSymbol] {
				fftBuffer[i] = complex(float64(sample), 0)
			}
			plan.transform(fftBuffer)

			syncBit := syncBits[symbolIndex] & 1
			for frequencyIndex := 0; frequencyIndex < frequencyCount; frequencyIndex++ {
				centerBin := firstBin + frequencyIndex
				p0 := powerAt(fftBuffer[centerBin-3])
				p1 := powerAt(fftBuffer[centerBin-1])
				p2 := powerAt(fftBuffer[centerBin+1])
				p3 := powerAt(fftBuffer[centerBin+3])
				all := p0 + p1 + p2 + p3
				totalPower[frequencyIndex] += all
				if syncBit == 0 {
					goodPower[frequencyIndex] += p0 + p2
				} else {
					goodPower[frequencyIndex] += p1 + p3
				}
			}
		}

		for i := range strengths {
			strengths[i] = totalPower[i] / float64(opts.PilotCount)
			strengthScratch[i] = strengths[i]
		}
		sort.Float64s(strengthScratch)
		median := strengthScratch[len(strengthScratch)/2]
		if median <= 0 {
			continue
		}
		for i := 0; i < frequencyCount; i++ {
			if totalPower[i] <= 0 {
				continue
			}
			score := goodPower[i] / totalPower[i]
			peakRatio := strengths[i] / median
			if score < opts.MinSyncScore || peakRatio < opts.MinPeakRatio {
				continue
			}
			rank := (score - 0.5) * math.Log1p(peakRatio)
			centerHz := float64(firstBin+i) * binWidth
			candidate := SearchCandidate{
				StartSample:       start,
				StartSeconds:      float64(start) / float64(sampleRate),
				CenterHz:          centerHz,
				SyncEnergyScore:   score,
				PeakRatio:         peakRatio,
				CoarseStartSample: start,
				CoarseCenterHz:    centerHz,
				SearchRank:        rank,
			}
			bestByFrequency[i].supportCount++
			if rank > bestByFrequency[i].rank {
				bestByFrequency[i].candidate = candidate
				bestByFrequency[i].rank = rank
			}
		}
	}

	candidates := make([]scoredBin, 0, frequencyCount)
	for _, item := range bestByFrequency {
		if item.rank <= 0 {
			continue
		}
		// Frequency consistency measures how often this same frequency bin
		// produced a usable sync/peak candidate across the coarse timing scan.
		// It gives persistent frequency evidence a modest advantage over a
		// one-off sync-score spike.
		item.candidate.FrequencyConsistency = float64(item.supportCount) / float64(len(startPositions))
		item.rank *= 0.8 + 0.4*item.candidate.FrequencyConsistency
		item.candidate.SearchRank = item.rank
		candidates = append(candidates, item)
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].rank > candidates[j].rank })

	selected := make([]SearchCandidate, 0, opts.MaxCandidates)
	for _, item := range candidates {
		duplicate := false
		for _, prior := range selected {
			if candidateDuplicate(prior, item.candidate, opts.DedupFrequencyHz, opts.DedupTimeSeconds) {
				duplicate = true
				break
			}
		}
		if duplicate {
			continue
		}
		selected = append(selected, item.candidate)
		if len(selected) >= opts.MaxCandidates {
			break
		}
	}

	refinedCount := 0
	for i := range selected {
		refined, refineErr := RefineSearchCandidate(
			samples, sampleRate, samplesPerSymbol, syncBits, selected[i],
			opts.RefineTimeRadiusMS, opts.RefineTimeStepMS,
			opts.RefineFrequencyRadius, opts.RefineFrequencyStep, opts.RefinePilotCount,
		)
		if refineErr != nil {
			return SearchResult{}, fmt.Errorf("refine candidate at %.3f Hz: %w", selected[i].CenterHz, refineErr)
		}
		selected[i] = refined
		refinedCount++
	}
	selected = deduplicateSearchCandidates(selected, opts.DedupFrequencyHz, opts.DedupTimeSeconds, opts.MaxCandidates)

	verified := make([]SearchCandidate, 0, len(selected))
	for i := range selected {
		candidate := selected[i]
		window := samples[candidate.StartSample : candidate.StartSample+messageSamples]
		// Verify the refined frequency on all 162 sync symbols. Goertzel
		// evaluation supports sub-bin frequency estimates (unlike the coarse FFT grid).
		verifiedScore := fullSyncEnergyScore(window, sampleRate, samplesPerSymbol, candidate.CenterHz, syncBits)
		candidate.SyncEnergyScore = verifiedScore
		if verifiedScore < opts.MinSyncScore {
			continue
		}
		symbols, confidence, demodErr := Demodulate4FSK(window, sampleRate, samplesPerSymbol, candidate.CenterHz)
		if demodErr != nil {
			return SearchResult{}, fmt.Errorf("demodulate candidate at %.3f Hz: %w", candidate.CenterHz, demodErr)
		}
		candidate.Symbols = symbols
		candidate.HardSyncMatches = 0
		candidate.MeanToneConfidence = 0
		for j, symbol := range symbols {
			if symbol&1 == syncBits[j]&1 {
				candidate.HardSyncMatches++
			}
			candidate.MeanToneConfidence += confidence[j]
		}
		candidate.MeanToneConfidence /= float64(len(confidence))
		verified = append(verified, candidate)
	}

	return SearchResult{
		Candidates:        verified,
		TimeOffsetsTried:  len(startPositions),
		FrequencyBins:     frequencyCount,
		PilotSymbols:      len(pilotIndices),
		FrequencyStepHz:   binWidth,
		RefinedCandidates: refinedCount,
	}, nil
}

func powerAt(value complex128) float64 {
	real, imag := real(value), imag(value)
	return real*real + imag*imag
}

// candidateDuplicate identifies repeated detections of the same transmission
// within a local frequency/time neighbourhood. Separate WSPR slots remain
// distinct even when they use the same audio frequency.
func candidateDuplicate(a, b SearchCandidate, frequencyToleranceHz, timeToleranceSeconds float64) bool {
	return math.Abs(a.CenterHz-b.CenterHz) < frequencyToleranceHz &&
		math.Abs(a.StartSeconds-b.StartSeconds) < timeToleranceSeconds
}

func deduplicateSearchCandidates(candidates []SearchCandidate, frequencyToleranceHz, timeToleranceSeconds float64, limit int) []SearchCandidate {
	if limit <= 0 {
		return nil
	}
	selected := make([]SearchCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		duplicate := false
		for _, prior := range selected {
			if candidateDuplicate(prior, candidate, frequencyToleranceHz, timeToleranceSeconds) {
				duplicate = true
				break
			}
		}
		if duplicate {
			continue
		}
		selected = append(selected, candidate)
		if len(selected) >= limit {
			break
		}
	}
	return selected
}
