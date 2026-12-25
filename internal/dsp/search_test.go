package dsp

import (
	"math"
	"testing"

	"github.com/petrvsrex/glenda-wspr/internal/wspr"
)

func TestSearchWSPRFindsOffsetAndFrequency(t *testing.T) {
	const (
		sampleRate       = 12000
		samplesPerSymbol = 8192
		startSeconds     = 2.4
		centerHz         = 1507.3
	)
	symbols, err := wspr.EncodeType1("PD2K", "JO21", 10)
	if err != nil {
		t.Fatal(err)
	}
	signal := synthesizeSymbols(symbols, sampleRate, samplesPerSymbol, centerHz)
	start := int(startSeconds * sampleRate)
	samples := make([]int16, start+len(signal)+sampleRate)
	copy(samples[start:], signal)

	opts := DefaultSearchOptions()
	opts.MinCenterHz = 1490
	opts.MaxCenterHz = 1520
	opts.TimeStepMS = 100
	opts.PilotCount = 24
	opts.MaxCandidates = 4
	result, err := SearchWSPR(samples, sampleRate, samplesPerSymbol, wspr.SyncSequence(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Candidates) == 0 {
		t.Fatal("search found no candidate")
	}
	best := result.Candidates[0]
	if delta := best.StartSeconds - startSeconds; delta < -0.051 || delta > 0.051 {
		t.Errorf("start time = %.3f s, want %.3f s (+/- 50 ms)", best.StartSeconds, startSeconds)
	}
	if delta := best.CenterHz - centerHz; delta < -0.4 || delta > 0.4 {
		t.Errorf("centre frequency = %.3f Hz, want %.3f Hz (+/- 0.4 Hz)", best.CenterHz, centerHz)
	}
	if best.SyncEnergyScore < 0.80 {
		t.Errorf("sync energy score = %.4f, want >= 0.80", best.SyncEnergyScore)
	}
	if best.HardSyncMatches < 150 {
		t.Errorf("hard sync matches = %d, want >= 150", best.HardSyncMatches)
	}
	if best.FrequencyConsistency <= 0 || best.FrequencyConsistency > 1 {
		t.Errorf("frequency consistency = %.4f, want a value in (0,1]", best.FrequencyConsistency)
	}
}

func TestSearchWSPRFindsTwoFrequencyChannels(t *testing.T) {
	const (
		sampleRate       = 12000
		samplesPerSymbol = 8192
		startSeconds     = 1.5
	)
	firstSymbols, err := wspr.EncodeType1("PD2K", "JO21", 10)
	if err != nil {
		t.Fatal(err)
	}
	secondSymbols, err := wspr.EncodeType1("K1ABC", "FN42", 37)
	if err != nil {
		t.Fatal(err)
	}
	first := synthesizeSymbols(firstSymbols, sampleRate, samplesPerSymbol, 1480.0)
	second := synthesizeSymbols(secondSymbols, sampleRate, samplesPerSymbol, 1540.0)
	start := int(startSeconds * sampleRate)
	messageLength := len(first)
	samples := make([]int16, start+messageLength+sampleRate)
	for i := 0; i < messageLength; i++ {
		combined := int32(first[i])/2 + int32(second[i])/2
		if combined > 32767 {
			combined = 32767
		}
		if combined < -32768 {
			combined = -32768
		}
		samples[start+i] = int16(combined)
	}

	opts := DefaultSearchOptions()
	opts.MinCenterHz = 1470
	opts.MaxCenterHz = 1550
	opts.TimeStepMS = 100
	opts.PilotCount = 24
	opts.MaxCandidates = 8
	result, err := SearchWSPR(samples, sampleRate, samplesPerSymbol, wspr.SyncSequence(), opts)
	if err != nil {
		t.Fatal(err)
	}
	foundFirst, foundSecond := false, false
	for _, candidate := range result.Candidates {
		if absFloat(candidate.CenterHz-1480) < 0.5 {
			foundFirst = true
		}
		if absFloat(candidate.CenterHz-1540) < 0.5 {
			foundSecond = true
		}
	}
	if !foundFirst || !foundSecond {
		t.Fatalf("did not find both synthetic signals: candidates=%+v", result.Candidates)
	}
}

func TestSearchWSPRRejectsTooShortRecording(t *testing.T) {
	opts := DefaultSearchOptions()
	_, err := SearchWSPR(make([]int16, 8192), 12000, 8192, wspr.SyncSequence(), opts)
	if err == nil {
		t.Fatal("expected short recording error")
	}
}

func absFloat(value float64) float64 {
	if value < 0 {
		return -value
	}
	return value
}

func TestRefineSearchCandidateFindsSubBinFrequencyAndTiming(t *testing.T) {
	const (
		sampleRate       = 12000
		samplesPerSymbol = 8192
		actualStart      = 2.4
		actualCenter     = 1507.3
	)
	symbols, err := wspr.EncodeType1("PD2K", "JO21", 10)
	if err != nil {
		t.Fatal(err)
	}
	signal := synthesizeSymbols(symbols, sampleRate, samplesPerSymbol, actualCenter)
	start := int(actualStart * sampleRate)
	samples := make([]int16, start+len(signal)+sampleRate)
	copy(samples[start:], signal)

	coarse := SearchCandidate{
		StartSample:  int(2.35 * sampleRate),
		StartSeconds: 2.35,
		CenterHz:     1507.0,
	}
	got, err := RefineSearchCandidate(
		samples, sampleRate, samplesPerSymbol, wspr.SyncSequence(), coarse,
		50, 25, 0.4, 0.2, 24,
	)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Refined {
		t.Fatal("candidate was not marked as refined")
	}
	if delta := math.Abs(got.StartSeconds - actualStart); delta > 0.012 {
		t.Errorf("refined start = %.4f s, want %.4f s (delta %.4f)", got.StartSeconds, actualStart, delta)
	}
	if delta := math.Abs(got.CenterHz - actualCenter); delta > 0.11 {
		t.Errorf("refined centre = %.3f Hz, want %.3f Hz (delta %.3f)", got.CenterHz, actualCenter, delta)
	}
	if got.RefinementScore < 0.95 {
		t.Errorf("refinement score = %.4f, want >= 0.95", got.RefinementScore)
	}
	if math.Abs(got.FrequencyShiftHz) > 0.4 {
		t.Errorf("frequency shift = %.3f Hz, want within refinement radius", got.FrequencyShiftHz)
	}
}

func TestCandidateDuplicateUsesBothFrequencyAndTime(t *testing.T) {
	base := SearchCandidate{CenterHz: 1500, StartSeconds: 2.0}
	near := SearchCandidate{CenterHz: 1502, StartSeconds: 2.5}
	otherFrequency := SearchCandidate{CenterHz: 1506, StartSeconds: 2.1}
	otherSlot := SearchCandidate{CenterHz: 1500.2, StartSeconds: 5.0}
	if !candidateDuplicate(base, near, 4.5, 2.0) {
		t.Fatal("nearby same-transmission candidate was not considered duplicate")
	}
	if candidateDuplicate(base, otherFrequency, 4.5, 2.0) {
		t.Fatal("separate frequency channel was incorrectly deduplicated")
	}
	if candidateDuplicate(base, otherSlot, 4.5, 2.0) {
		t.Fatal("separate WSPR slot was incorrectly deduplicated")
	}
}

func TestDeduplicateSearchCandidatesAfterRefinement(t *testing.T) {
	candidates := []SearchCandidate{
		{CenterHz: 1500.1, StartSeconds: 2.0, SearchRank: 10},
		{CenterHz: 1501.0, StartSeconds: 2.5, SearchRank: 9},
		{CenterHz: 1507.0, StartSeconds: 2.1, SearchRank: 8},
		{CenterHz: 1500.2, StartSeconds: 5.0, SearchRank: 7},
	}
	got := deduplicateSearchCandidates(candidates, 4.5, 2.0, 24)
	if len(got) != 3 {
		t.Fatalf("got %d distinct candidates, want 3: %+v", len(got), got)
	}
	if got[0].CenterHz != 1500.1 || got[1].CenterHz != 1507.0 || got[2].StartSeconds != 5.0 {
		t.Fatalf("unexpected deduplicated order: %+v", got)
	}
}

func TestSearchWSPRRejectsCandidateLimitAboveMaximum(t *testing.T) {
	opts := DefaultSearchOptions()
	opts.MaxCandidates = maxSupportedCandidates + 1
	samples := make([]int16, wspr.SymbolCount*8192)
	_, err := SearchWSPR(samples, 12000, 8192, wspr.SyncSequence(), opts)
	if err == nil {
		t.Fatal("expected candidate limit validation error")
	}
}
