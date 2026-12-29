// SPDX-License-Identifier: GPL-3.0-or-later
package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/petrvsrex/glenda-wspr/internal/wav"
	"github.com/petrvsrex/glenda-wspr/internal/wspr"
	"github.com/petrvsrex/glenda-wspr/internal/wsprd"
)

func TestMakeWSPRDecoderOptions(t *testing.T) {
	options, err := makeWSPRDecoderOptions(160, 32, 2, true, true, 2500)
	if err != nil {
		t.Fatal(err)
	}
	if options.Candidates.MaxCandidates != 160 || options.MaxFineCandidates != 32 || options.MaxPasses != 2 {
		t.Fatalf("unexpected decoder limits: %+v", options)
	}
	if options.Fano.MaxCyclesPerBit != 2500 {
		t.Fatalf("Fano max cycles per bit = %d, want 2500", options.Fano.MaxCyclesPerBit)
	}
	if options.Candidates.MinOffsetHz != -150 || options.Candidates.MaxOffsetHz != 150 || !options.Candidates.MoreCandidates {
		t.Fatalf("wideband/more-candidates options not applied: %+v", options.Candidates)
	}
	for _, tc := range []struct {
		candidates, fine, passes int
	}{
		{0, 24, 3},
		{201, 24, 3},
		{24, 0, 3},
		{24, 201, 3},
		{24, 24, 0},
		{24, 24, 6},
	} {
		if _, err := makeWSPRDecoderOptions(tc.candidates, tc.fine, tc.passes, false, false, 10000); err == nil {
			t.Errorf("makeWSPRDecoderOptions(%d,%d,%d) accepted invalid limits", tc.candidates, tc.fine, tc.passes)
		}
	}
	if _, err := makeWSPRDecoderOptions(24, 24, 1, false, false, 0); err == nil {
		t.Fatal("zero Fano cycle limit was accepted")
	}
	maxAllowedFanoCycles := uint((^uint32(0) - 2) / 81)
	if _, err := makeWSPRDecoderOptions(24, 24, 1, false, false, maxAllowedFanoCycles+1); err == nil {
		t.Fatal("Fano cycle limit above the safe maximum was accepted")
	}
	defaults, err := makeWSPRDecoderOptions(200, 200, 3, false, false, 10000)
	if err != nil {
		t.Fatal(err)
	}
	if defaults.Fano.MaxCyclesPerBit != 10000 {
		t.Fatalf("default Fano max cycles per bit = %d, want 10000", defaults.Fano.MaxCyclesPerBit)
	}
}

func TestBuildWSPRDecoderReportFromEncodedWAV(t *testing.T) {
	word, err := wspr.PackType1("PD2K", "JO21", 10)
	if err != nil {
		t.Fatal(err)
	}
	payload := modulate(wspr.EncodeWord(word), defaultCenterToneHz, 0.75)
	const leadingSilence = 2 * sampleRate
	samples := make([]int16, leadingSilence+len(payload))
	copy(samples[leadingSilence:], payload)

	filename := filepath.Join(t.TempDir(), "native-wsprd.wav")
	file, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}
	if err := wav.WritePCM16(file, sampleRate, samples); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	options := wsprd.DefaultDecoderOptions()
	options.MaxPasses = 1
	options.Candidates.MaxCandidates = 100
	options.MaxFineCandidates = 40
	report, err := buildWSPRDecoderReport(filename, options)
	if err != nil {
		t.Fatalf("buildWSPRDecoderReport: %v", err)
	}
	if report.Decoder != "wsprd" || report.AudioSampleRate != sampleRate {
		t.Fatalf("unexpected report metadata: %+v", report)
	}
	if report.FanoMaxCyclesPerBit != 10000 {
		t.Fatalf("reported Fano max cycles per bit = %d, want 10000", report.FanoMaxCyclesPerBit)
	}
	if len(report.BlockSizes) != 3 || report.BlockSizes[0] != 1 ||
		report.BlockSizes[1] != 2 || report.BlockSizes[2] != 3 {
		t.Errorf("unexpected wsprd deep-pass block plan: %v", report.BlockSizes)
	}
	wantJitter := []int{0, -8, 8, -16, 16, -24, 24, -32, 32, -40, 40, -48, 48, -56, 56, -64, 64}
	if len(report.JitterOffsets) != len(wantJitter) {
		t.Fatalf("jitter configuration = %v, want %v", report.JitterOffsets, wantJitter)
	}
	for i := range wantJitter {
		if report.JitterOffsets[i] != wantJitter[i] {
			t.Errorf("jitter configuration[%d] = %d, want %d", i, report.JitterOffsets[i], wantJitter[i])
		}
	}
	if report.CandidateCount == 0 || report.RefinedCandidates == 0 {
		t.Fatalf("native decoder did not acquire or refine candidates: %+v", report)
	}
	found := false
	for _, candidate := range report.Candidates {
		if candidate.AttemptStatus == "" {
			t.Errorf("candidate report is missing its attempt status: %+v", candidate)
		}
		if candidate.FECStatus == "unconfirmed" && candidate.Message != nil &&
			candidate.Message.Callsign == "PD2K" && candidate.Message.Locator == "JO21" && candidate.Message.PowerDBm == 10 {
			if candidate.FanoCycles == 0 || candidate.SoftSymbolRMS <= 0 {
				t.Errorf("decoded candidate is missing Fano/RMS diagnostics: %+v", candidate)
			}
			if candidate.AttemptStatus != "decoded" || !candidate.FineSyncAttempted {
				t.Errorf("decoded candidate is missing synchronization/attempt status: %+v", candidate)
			}
			if candidate.CoarseStartSample <= 0 || candidate.CoarseValidSymbols <= 0 {
				t.Errorf("decoded candidate is missing coarse-sync estimates: %+v", candidate)
			}
			if len(candidate.BlockTrials) == 0 || candidate.BlockTrials[len(candidate.BlockTrials)-1].Status != "decoded" {
				t.Errorf("decoded candidate is missing successful block-trial diagnostics: %+v", candidate.BlockTrials)
			}
			if candidate.BlockTrials[len(candidate.BlockTrials)-1].JitterSamples != 0 ||
				candidate.SelectedJitterSamples != 0 {
				t.Errorf("first successful synthetic decode selected jitter %+d; want zero-offset first trial", candidate.SelectedJitterSamples)
			}
			if len(report.Passes) != 1 || report.Passes[0].CoarseMaxDriftHz != 4 ||
				report.Passes[0].FineDriftRangeHz != 0.5 ||
				report.Passes[0].MinSyncThreshold != 0.12 ||
				report.Passes[0].FanoDecoded != 1 || report.Passes[0].FECDecoded != 1 {
				t.Errorf("unexpected first-pass wsprd settings and decode counts: %+v", report.Passes)
			}
			if candidate.FanoMaxProgress != 80 {
				t.Errorf("Fano max progress = %d, want 80", candidate.FanoMaxProgress)
			}
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("native CLI report did not contain encoded message: candidates=%+v", report.Candidates)
	}
	if report.ElapsedSeconds <= 0 || report.DurationSeconds <= 0 {
		t.Fatalf("missing timing measurements: %+v", report)
	}
}

func TestRunDecodeDefaultsToWSPRDecoder(t *testing.T) {
	word, err := wspr.PackType1("PD2K", "JO21", 10)
	if err != nil {
		t.Fatal(err)
	}
	payload := modulate(wspr.EncodeWord(word), defaultCenterToneHz, defaultAmplitude)
	samples := make([]int16, 2*sampleRate+len(payload))
	copy(samples[2*sampleRate:], payload)

	filename := filepath.Join(t.TempDir(), "default-wsprd.wav")
	file, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}
	if err := wav.WritePCM16(file, sampleRate, samples); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	outputFile, err := os.Create(filepath.Join(t.TempDir(), "default-wsprd.json"))
	if err != nil {
		t.Fatal(err)
	}
	originalStdout := os.Stdout
	os.Stdout = outputFile
	runErr := func() error {
		defer func() { os.Stdout = originalStdout }()
		return runDecode([]string{
			"-input", filename,
			"-json",
			"-wsprd-candidates", "100",
			"-wsprd-max-fine-candidates", "40",
			"-wsprd-passes", "1",
		})
	}()
	if closeErr := outputFile.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if runErr != nil {
		t.Fatalf("runDecode with default decoder: %v", runErr)
	}

	encoded, err := os.ReadFile(outputFile.Name())
	if err != nil {
		t.Fatal(err)
	}
	var report wsprdDecoderReport
	if err := json.Unmarshal(encoded, &report); err != nil {
		t.Fatalf("decode default report JSON: %v\n%s", err, encoded)
	}
	if report.Decoder != "wsprd" {
		t.Fatalf("default decoder = %q, want wsprd", report.Decoder)
	}
	if report.FanoMaxCyclesPerBit != 10000 {
		t.Fatalf("default Fano max cycles per bit = %d, want 10000", report.FanoMaxCyclesPerBit)
	}
	if report.DecodedCount != 1 {
		t.Fatalf("default wsprd decoder reported %d messages; want 1", report.DecodedCount)
	}

	found := false
	for _, candidate := range report.Candidates {
		if candidate.Message != nil &&
			candidate.Message.Callsign == "PD2K" &&
			candidate.Message.Locator == "JO21" &&
			candidate.Message.PowerDBm == 10 {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("default wsprd decoder did not recover PD2K JO21 10: %+v", report.Candidates)
	}
}

func TestRunDecodeCompareEmitsCombinedJSON(t *testing.T) {
	word, err := wspr.PackType1("PD2K", "JO21", 10)
	if err != nil {
		t.Fatal(err)
	}
	payload := modulate(wspr.EncodeWord(word), defaultCenterToneHz, 0.75)
	samples := make([]int16, 2*sampleRate+len(payload))
	copy(samples[2*sampleRate:], payload)
	filename := filepath.Join(t.TempDir(), "compare.wav")
	file, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}
	if err := wav.WritePCM16(file, sampleRate, samples); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	outputFile, err := os.Create(filepath.Join(t.TempDir(), "compare.json"))
	if err != nil {
		t.Fatal(err)
	}
	originalStdout := os.Stdout
	os.Stdout = outputFile
	runErr := runDecode([]string{
		"-input", filename,
		"-decoder", "compare",
		"-json",
		"-min-frequency", "1498",
		"-max-frequency", "1502",
		"-time-step-ms", "5000",
		"-max-candidates", "8",
		"-wsprd-candidates", "100",
		"-wsprd-max-fine-candidates", "24",
		"-wsprd-passes", "1",
		"-wsprd-fano-max-cycles-per-bit", "2000",
	})
	os.Stdout = originalStdout
	if closeErr := outputFile.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if runErr != nil {
		t.Fatalf("runDecode compare: %v", runErr)
	}
	encoded, err := os.ReadFile(outputFile.Name())
	if err != nil {
		t.Fatal(err)
	}
	var report decoderComparisonReport
	if err := json.Unmarshal(encoded, &report); err != nil {
		t.Fatalf("decode comparison JSON: %v\n%s", err, encoded)
	}
	if report.Decoder != "compare" || report.Legacy.Input != filename || report.WSPR.Input != filename {
		t.Fatalf("comparison report has incorrect decoder/input metadata: %+v", report)
	}
	if report.WSPR.DecodedCount != 1 {
		t.Fatalf("native decoder reported %d messages; want 1: %+v", report.WSPR.DecodedCount, report.WSPR.Candidates)
	}
	if report.WSPR.FanoMaxCyclesPerBit != 2000 {
		t.Fatalf("configured Fano max cycles per bit = %d, want 2000", report.WSPR.FanoMaxCyclesPerBit)
	}
}
