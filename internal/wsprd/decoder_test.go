// SPDX-License-Identifier: GPL-3.0-or-later
package wsprd

import (
	"errors"
	"math"
	"testing"

	"github.com/petrvsrex/glenda-wspr/internal/wspr"
)

func TestDecodeWSPR2FindsSingleEncodedSignal(t *testing.T) {
	word, err := wspr.PackType1("K1ABC", "FN42", 37)
	if err != nil {
		t.Fatal(err)
	}
	baseband := make([]complex64, WSPR2BasebandSamples)
	addSyntheticWSPR(baseband, wspr.EncodeWord(word), 768, 7.32421875, 2.0, 0.1)

	options := DefaultDecoderOptions()
	options.Candidates.MaxCandidates = 60
	options.MaxFineCandidates = 24
	options.BlockSizes = []int{1, 2, 3}
	options.MaxPasses = 1
	got, err := DecodeWSPR2(baseband, options)
	if err != nil {
		t.Fatalf("DecodeWSPR2: %v", err)
	}
	if len(got.Messages) != 1 {
		t.Fatalf("decoded %d messages; passes=%+v attempts=%+v", len(got.Messages), got.Passes, got.Attempts)
	}
	if got.Messages[0].PayloadWord != word {
		t.Fatalf("payload %#013x, want %#013x", got.Messages[0].PayloadWord, word)
	}
	if got.Messages[0].BlockSize != 1 {
		t.Errorf("block size %d, want 1", got.Messages[0].BlockSize)
	}
	if got.Messages[0].Subtraction != nil {
		t.Error("single-pass mode must not subtract decoded signals")
	}
	var decodedAttempt *CandidateAttempt
	for index := range got.Attempts {
		if got.Attempts[index].Status == "decoded" {
			decodedAttempt = &got.Attempts[index]
			break
		}
	}
	if decodedAttempt == nil {
		t.Fatalf("no successful candidate attempt recorded: %+v", got.Attempts)
	}
	if !decodedAttempt.FineSyncAttempted || decodedAttempt.FineSearchApplied != got.Messages[0].Fine.FineSearchApplied {
		t.Errorf("fine-sync diagnostics do not match decoded signal: %+v", decodedAttempt)
	}
	if decodedAttempt.CoarseStartSample <= 0 || decodedAttempt.CoarseValidSymbols <= 0 ||
		decodedAttempt.CoarseFrequencyOffsetHz == 0 {
		t.Errorf("incomplete coarse-sync diagnostics: %+v", decodedAttempt)
	}
	if len(decodedAttempt.BlockTrials) != 1 || decodedAttempt.BlockTrials[0].Status != "decoded" {
		t.Fatalf("expected one successful block trial, got %+v", decodedAttempt.BlockTrials)
	}
	trial := decodedAttempt.BlockTrials[0]
	if trial.BlockSize != got.Messages[0].BlockSize || trial.RMS <= 0 || !trial.FanoCompleted {
		t.Errorf("incomplete successful block diagnostics: %+v", trial)
	}
	if trial.FanoCycles == 0 || trial.FanoMaxProgress != 80 {
		t.Errorf("unexpected Fano completion diagnostics: %+v", trial)
	}
	if len(got.Passes) != 1 || got.Passes[0].Decoded != 1 {
		t.Errorf("unexpected pass statistics: %+v", got.Passes)
	}
}

func TestDecodeWSPR2SubtractionFindsSecondSignalOnNextPass(t *testing.T) {
	firstWord, err := wspr.PackType1("K1ABC", "FN42", 37)
	if err != nil {
		t.Fatal(err)
	}
	secondWord, err := wspr.PackType1("W9XYZ", "EM10", 23)
	if err != nil {
		t.Fatal(err)
	}
	baseband := make([]complex64, WSPR2BasebandSamples)
	// The weaker transmission is deliberately below the first one in level.
	// Both have the same timing but occupy well-separated WSPR channels.
	addSyntheticWSPR(baseband, wspr.EncodeWord(firstWord), 768, -28.0, 0.5, 0.10)
	addSyntheticWSPR(baseband, wspr.EncodeWord(secondWord), 768, 34.0, -0.5, 0.045)

	options := DefaultDecoderOptions()
	options.Candidates.MaxCandidates = 1
	options.MaxFineCandidates = 1
	options.BlockSizes = []int{1, 2, 3, 6}
	options.MaxPasses = 3
	got, err := DecodeWSPR2(baseband, options)
	if err != nil {
		t.Fatalf("DecodeWSPR2: %v", err)
	}
	found := map[uint64]int{}
	for _, message := range got.Messages {
		found[message.PayloadWord] = message.Pass
	}
	if _, ok := found[firstWord]; !ok {
		t.Fatalf("strong signal was not decoded; messages=%+v passes=%+v attempts=%+v", got.Messages, got.Passes, got.Attempts)
	}
	if _, ok := found[secondWord]; !ok {
		t.Fatalf("weak signal was not decoded; messages=%+v passes=%+v attempts=%+v", got.Messages, got.Passes, got.Attempts)
	}
	if len(got.Passes) < 2 {
		t.Fatalf("got %d passes, want re-search after subtraction: %+v", len(got.Passes), got.Passes)
	}
	if got.Passes[0].Subtracted != 1 {
		t.Fatalf("first pass subtracted %d signals, want 1: %+v", got.Passes[0].Subtracted, got.Passes)
	}
	if got.Passes[1].Decoded < 1 {
		t.Fatalf("second pass did not decode the residual signal: %+v", got.Passes)
	}
	if found[firstWord] != 0 {
		t.Fatalf("strong signal decoded on pass %d, want pass 0", found[firstWord])
	}
	if found[secondWord] < 1 {
		t.Fatalf("weak signal decoded on pass %d, want a later pass", found[secondWord])
	}
}

func TestTryDecodeBlocksStopsAfterFanoPayloadRejection(t *testing.T) {
	// This is an encoded convolutional codeword, but word zero is not a valid
	// WSPR Type 1/2/3 payload. wsprd stops the jitter loop after Fano succeeds.
	baseband := make([]complex64, WSPR2BasebandSamples)
	addSyntheticWSPR(baseband, wspr.EncodeWord(0), 768, 7.32421875, 2.0, 0.1)
	fine := FineSync{
		StartSample:       768,
		FrequencyOffsetHz: 7.32421875,
		DriftHz:           2.0,
		Sync:              1.0,
	}
	options := DefaultDecoderOptions()
	_, _, blockSize, jitter, trials, err := tryDecodeBlocks(baseband, fine, options, 0)
	if !errors.Is(err, ErrInvalidWSPRPayload) {
		t.Fatalf("decode error = %v, want ErrInvalidWSPRPayload", err)
	}
	if blockSize != 1 || jitter != 0 {
		t.Fatalf("selected block/jitter = %d / %d, want 1 / 0", blockSize, jitter)
	}
	if len(trials) != 1 || trials[0].Status != "fano-decoded-invalid-payload" || !trials[0].FanoCompleted {
		t.Fatalf("invalid payload should stop after its first successful Fano trial: %+v", trials)
	}
}

func TestDecoderOptionsDefaultAndValidation(t *testing.T) {
	got, err := normalizeDecoderOptions(DecoderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got.MaxPasses != 3 || got.MaxFineCandidates != WSPR2MaximumAcquisitionCandidates || got.Candidates.MaxCandidates != WSPR2MaximumAcquisitionCandidates {
		t.Fatalf("unexpected defaults: %+v", got)
	}
	bad := DefaultDecoderOptions()
	bad.MaxPasses = 0 - 1
	if _, err := normalizeDecoderOptions(bad); err == nil {
		t.Fatal("expected invalid pass count")
	}
	bad = DefaultDecoderOptions()
	bad.BlockSizes = []int{1, 1}
	if _, err := normalizeDecoderOptions(bad); err == nil {
		t.Fatal("expected duplicate block-size error")
	}
	bad = DefaultDecoderOptions()
	bad.JitterOffsets = []int{0, -8, -8}
	if _, err := normalizeDecoderOptions(bad); err == nil {
		t.Fatal("expected duplicate jitter-offset error")
	}
	bad = DefaultDecoderOptions()
	bad.JitterOffsets = []int{8, 0}
	if _, err := normalizeDecoderOptions(bad); err == nil {
		t.Fatal("expected jitter offsets to start at zero")
	}
}

func TestWSPRPassDecodePlanAndJitterOrder(t *testing.T) {
	options := DefaultDecoderOptions()
	for _, pass := range []int{0, 1} {
		plan := decodeBlockPlan(pass, options)
		if len(plan) != 1 || plan[0] != (blockDecodePlan{BlockSize: 1}) {
			t.Errorf("pass %d plan = %+v, want one-symbol noncoherent detection", pass, plan)
		}
	}
	deep := decodeBlockPlan(2, options)
	want := []blockDecodePlan{
		{BlockSize: 1},
		{BlockSize: 2},
		{BlockSize: 3},
		{BlockSize: 1, BitMetric: true},
	}
	if len(deep) != len(want) {
		t.Fatalf("deep-pass plan = %+v, want %+v", deep, want)
	}
	for i := range want {
		if deep[i] != want[i] {
			t.Errorf("deep-pass plan[%d] = %+v, want %+v", i, deep[i], want[i])
		}
	}
	wantJitter := []int{0, -8, 8, -16, 16, -24, 24, -32, 32, -40, 40, -48, 48, -56, 56, -64, 64}
	gotJitter := defaultJitterOffsets()
	if len(gotJitter) != len(wantJitter) {
		t.Fatalf("jitter offsets = %v, want %v", gotJitter, wantJitter)
	}
	for i := range wantJitter {
		if gotJitter[i] != wantJitter[i] {
			t.Errorf("jitter offsets[%d] = %d, want %d", i, gotJitter[i], wantJitter[i])
		}
	}
}

func TestDecodeWSPR2DoesNotModifyInput(t *testing.T) {
	word, err := wspr.PackType1("K1ABC", "FN42", 37)
	if err != nil {
		t.Fatal(err)
	}
	baseband := make([]complex64, WSPR2BasebandSamples)
	addSyntheticWSPR(baseband, wspr.EncodeWord(word), 768, 0, 0, 0.1)
	original := append([]complex64(nil), baseband...)
	options := DefaultDecoderOptions()
	options.MaxPasses = 1
	options.Candidates.MaxCandidates = 40
	options.MaxFineCandidates = 12
	_, err = DecodeWSPR2(baseband, options)
	if err != nil {
		t.Fatal(err)
	}
	for i := range baseband {
		if baseband[i] != original[i] {
			t.Fatalf("input sample %d was modified", i)
		}
	}
}

func TestDuplicateFineSyncUsesBothFrequencyAndTime(t *testing.T) {
	options := DefaultDecoderOptions()
	prior := FineSync{StartSample: 1000, FrequencyOffsetHz: 10}
	close := FineSync{StartSample: 1015, FrequencyOffsetHz: 10.04}
	if _, ok := findDuplicateFineSync([]FineSync{prior}, close, options); !ok {
		t.Fatal("near-identical synchronization hypotheses should be duplicates")
	}
	separateTime := FineSync{StartSample: 1016, FrequencyOffsetHz: 10.04}
	if _, ok := findDuplicateFineSync([]FineSync{prior}, separateTime, options); ok {
		t.Fatal("different transmission times must not be deduplicated")
	}
	separateFrequency := FineSync{StartSample: 1015, FrequencyOffsetHz: 10.05}
	if _, ok := findDuplicateFineSync([]FineSync{prior}, separateFrequency, options); ok {
		t.Fatal("frequency separation outside tolerance must not be deduplicated")
	}
}

func TestAveragePowerFromSpectrogramMatchesPublicHelper(t *testing.T) {
	baseband := make([]complex64, WSPR2BasebandSamples)
	for i := range baseband {
		phase := 2 * math.Pi * 13 * float64(i) / WSPR2BasebandSampleRate
		baseband[i] = complex(float32(0.1*math.Cos(phase)), float32(0.1*math.Sin(phase)))
	}
	spectrogram, err := ComputePowerSpectrogram(baseband)
	if err != nil {
		t.Fatal(err)
	}
	got := averagePowerFromSpectrogram(spectrogram)
	want, err := AveragePowerSpectrum(baseband)
	if err != nil {
		t.Fatal(err)
	}
	for i := range got {
		if math.Abs(got[i]-want[i]) > math.Max(1e-5, math.Abs(want[i])*1e-6) {
			t.Fatalf("bin %d average %.9g, public helper %.9g", i, got[i], want[i])
		}
	}
}

func TestDecodeWSPR2SilenceReturnsEmptyResult(t *testing.T) {
	baseband := make([]complex64, WSPR2BasebandSamples)
	got, err := DecodeWSPR2(baseband, DecoderOptions{})
	if err != nil {
		t.Fatalf("DecodeWSPR2 silence: %v", err)
	}
	if len(got.Messages) != 0 {
		t.Fatalf("silence produced %d messages", len(got.Messages))
	}
	if len(got.Passes) != 1 || got.Passes[0].StopReason != "residual spectrum is empty" {
		t.Fatalf("unexpected silence diagnostics: %+v", got.Passes)
	}
}

func TestDecodeWSPR2PCM16RejectsUnsupportedSampleRate(t *testing.T) {
	if _, err := DecodeWSPR2PCM16([]int16{1, 2, 3}, 44100, DecoderOptions{}); err == nil {
		t.Fatal("expected unsupported sample-rate error")
	}
}

func TestDecodeWSPR2WAVRejectsMalformedInput(t *testing.T) {
	if _, err := DecodeWSPR2WAV([]byte("not a WAV"), DecoderOptions{}); err == nil {
		t.Fatal("expected malformed WAV error")
	}
}

func TestDecodeWSPR2FindsType1Type2AndType3InOneRecording(t *testing.T) {
	cases := []struct {
		name      string
		word      uint64
		frequency float64
	}{
		{name: "type1", frequency: -34.0},
		{name: "type2", frequency: 0.0},
		{name: "type3", frequency: 35.0},
	}
	var err error
	cases[0].word, err = wspr.PackType1("K1ABC", "FN42", 37)
	if err != nil {
		t.Fatal(err)
	}
	cases[1].word, err = wspr.PackType2("PJ4/K1ABC", 37)
	if err != nil {
		t.Fatal(err)
	}
	cases[2].word, err = wspr.PackType3("W9XYZ", "EM10AB", 23)
	if err != nil {
		t.Fatal(err)
	}

	baseband := make([]complex64, WSPR2BasebandSamples)
	for _, tc := range cases {
		addSyntheticWSPR(baseband, wspr.EncodeWord(tc.word), 768, tc.frequency, 0, 0.08)
	}
	options := DefaultDecoderOptions()
	options.Candidates.MaxCandidates = 100
	options.MaxFineCandidates = 40
	options.BlockSizes = []int{1, 2, 3, 6}
	options.MaxPasses = 1
	got, err := DecodeWSPR2(baseband, options)
	if err != nil {
		t.Fatalf("DecodeWSPR2: %v", err)
	}
	found := make(map[uint64]bool, len(got.Messages))
	for _, message := range got.Messages {
		found[message.PayloadWord] = true
	}
	for _, tc := range cases {
		if !found[tc.word] {
			t.Errorf("%s payload %#013x not decoded; got=%+v passes=%+v attempts=%+v", tc.name, tc.word, got.Messages, got.Passes, got.Attempts)
		}
	}
}


func TestCaptureWSPRSoftSymbolsFrequencyWindowAndCopy(t *testing.T) {
	var values [wsprdSymbolCount]uint8
	values[0] = 17
	values[wsprdSymbolCount-1] = 239

	for _, test := range []struct {
		frequency float64
		want      bool
	}{
		{frequency: -12.0, want: true},
		{frequency: -8.0, want: true},
		{frequency: -4.0, want: true},
		{frequency: 0.0, want: true},
		{frequency: -12.001, want: false},
		{frequency: 0.001, want: false},
	} {
		got := captureWSPRSoftSymbols(test.frequency, values)
		if !test.want {
			if got != nil {
				t.Errorf("frequency %.3f Hz: got %d captured symbols, want none", test.frequency, len(got))
			}
			continue
		}
		if len(got) != wsprdSymbolCount {
			t.Errorf("frequency %.3f Hz: got %d symbols, want %d", test.frequency, len(got), wsprdSymbolCount)
			continue
		}
		if got[0] != 17 || got[wsprdSymbolCount-1] != 239 {
			t.Errorf("frequency %.3f Hz: captured symbols do not match source endpoints", test.frequency)
		}
	}

	captured := captureWSPRSoftSymbols(-7.0, values)
	values[0] = 99
	if captured[0] != 17 {
		t.Errorf("captured symbols alias source array: first value = %d, want 17", captured[0])
	}
}
