package main

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/petrvsrex/glenda-wspr/internal/dsp"
	"github.com/petrvsrex/glenda-wspr/internal/wav"
	"github.com/petrvsrex/glenda-wspr/internal/wspr"
)

func TestWSPRtoneFrequencies(t *testing.T) {
	want := []float64{
		1497.802734375,
		1499.267578125,
		1500.732421875,
		1502.197265625,
	}

	for symbol := 0; symbol < len(want); symbol++ {
		got := toneFrequency(1500.0, byte(symbol))
		if math.Abs(got-want[symbol]) > 1e-9 {
			t.Errorf("symbol %d: got %.9f Hz, want %.9f Hz", symbol, got, want[symbol])
		}
	}
}

func TestModulateProducesExpectedSampleCount(t *testing.T) {
	symbols := []byte{0, 1, 2, 3}
	samples := modulate(symbols, defaultCenterToneHz, defaultAmplitude)
	want := len(symbols) * samplesPerSymbol
	if len(samples) != want {
		t.Fatalf("got %d samples, want %d", len(samples), want)
	}
}

func TestSelectMessageType(t *testing.T) {
	cases := []struct {
		requested, callsign, locator, want string
	}{
		{"auto", "PD2K", "JO21", "1"},
		{"auto", "PJ4/K1ABC", "", "2"},
		{"auto", "K1ABC", "FN42AX", "3"},
		{"auto", "PJ4/K1ABC", "FK52UD", "3"},
		{"2", "PJ4/K1ABC", "", "2"},
		{"3", "K1ABC", "FN42AX", "3"},
	}
	for _, tc := range cases {
		got, err := selectMessageType(tc.requested, tc.callsign, tc.locator)
		if err != nil {
			t.Errorf("selectMessageType(%q, %q, %q): %v", tc.requested, tc.callsign, tc.locator, err)
			continue
		}
		if got != tc.want {
			t.Errorf("selectMessageType(%q, %q, %q) = %q, want %q", tc.requested, tc.callsign, tc.locator, got, tc.want)
		}
	}
	if _, err := selectMessageType("4", "K1ABC", "FN42"); err == nil {
		t.Error("selectMessageType accepted unsupported type 4")
	}
}

func TestDecodeWAVAlignedEncoderOutput(t *testing.T) {
	const offsetSamples = 2 * sampleRate
	wantSymbols, err := wspr.EncodeType1("PD2K", "JO21", 10)
	if err != nil {
		t.Fatal(err)
	}
	payload := modulate(wantSymbols, defaultCenterToneHz, defaultAmplitude)
	samples := make([]int16, offsetSamples+len(payload))
	copy(samples[offsetSamples:], payload)

	filename := filepath.Join(t.TempDir(), "aligned.wav")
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

	got, err := decodeWAV(filename, defaultCenterToneHz, 2.0)
	if err != nil {
		t.Fatal(err)
	}
	if got.SampleRate != sampleRate {
		t.Errorf("sample rate = %d, want %d", got.SampleRate, sampleRate)
	}
	if got.StartSample != offsetSamples {
		t.Errorf("start sample = %d, want %d", got.StartSample, offsetSamples)
	}
	if got.SyncMatches != wspr.SymbolCount {
		t.Errorf("sync matches = %d, want %d", got.SyncMatches, wspr.SymbolCount)
	}
	if len(got.Symbols) != len(wantSymbols) {
		t.Fatalf("got %d symbols, want %d", len(got.Symbols), len(wantSymbols))
	}
	for i := range wantSymbols {
		if got.Symbols[i] != wantSymbols[i] {
			t.Errorf("symbol %d = %d, want %d", i, got.Symbols[i], wantSymbols[i])
		}
	}
	if got.MeanConfidence < 0.90 {
		t.Errorf("mean confidence = %.4f, want >= 0.90", got.MeanConfidence)
	}
}

func TestDecodeCandidateFanoPayload(t *testing.T) {
	wantWord, err := wspr.PackType1("PD2K", "JO21", 10)
	if err != nil {
		t.Fatal(err)
	}
	symbols := wspr.EncodeWord(wantWord)
	payload := modulate(symbols, defaultCenterToneHz, defaultAmplitude)
	startSample := 2 * sampleRate
	samples := make([]int16, startSample+len(payload))
	copy(samples[startSample:], payload)

	decoded, err := decodeCandidate(samples, sampleRate, dsp.SearchCandidate{
		StartSample: startSample,
		CenterHz:    defaultCenterToneHz,
	})
	if err != nil {
		t.Fatal(err)
	}
	message := decoded.Message
	if message.Type != 1 || message.Callsign != "PD2K" || message.Locator != "JO21" || message.PowerDBm != 10 {
		t.Fatalf("decoded message = %+v, want PD2K JO21 10 Type 1", message)
	}
	if !decoded.FanoCompleted || decoded.FanoPathMetric <= 0 {
		t.Fatalf("Fano result = %+v, want a completed positive path metric", decoded)
	}
}

func TestDecodeWAVRejectsNonWSPRRate(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "wrong-rate.wav")
	file, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}
	if err := wav.WritePCM16(file, 44100, make([]int16, wspr.SymbolCount*samplesPerSymbol)); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := decodeWAV(filename, defaultCenterToneHz, 0); err == nil {
		t.Fatal("expected unsupported sample-rate error")
	}
}

func TestDecodeWAVRejectsIncompleteTransmission(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "short.wav")
	file, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}
	short := make([]int16, wspr.SymbolCount*samplesPerSymbol-1)
	if err := wav.WritePCM16(file, sampleRate, short); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := decodeWAV(filename, defaultCenterToneHz, 0); err == nil {
		t.Fatal("expected incomplete-transmission error")
	}
}

func TestSetCandidateQualityUsesSignalMetricsAndPayloadValidation(t *testing.T) {
	metric := 128.0
	item := candidateReport{
		SyncEnergyScore:       0.9,
		MeanToneConfidence:    0.8,
		FrequencyConsistency:  0.75,
		FanoMetricPerInputBit: &metric,
		FECStatus:             "unconfirmed",
	}
	setCandidateQuality(&item)
	if item.QualityScore <= 0 || item.QualityScore > 1 {
		t.Fatalf("quality score = %.4f, want a value in (0,1]", item.QualityScore)
	}
	if item.FanoQualityComponent != 0.5 {
		t.Errorf("Fano component = %.4f, want 0.5", item.FanoQualityComponent)
	}
	if item.PayloadQualityComponent != 1 {
		t.Errorf("payload component = %.4f, want 1 for a structurally valid payload", item.PayloadQualityComponent)
	}
	withoutFano := candidateReport{
		SyncEnergyScore:      item.SyncEnergyScore,
		MeanToneConfidence:   item.MeanToneConfidence,
		FrequencyConsistency: item.FrequencyConsistency,
		FECStatus:            item.FECStatus,
	}
	setCandidateQuality(&withoutFano)
	if withoutFano.QualityScore >= item.QualityScore {
		t.Errorf("candidate with Fano evidence should rank above identical candidate without it: %.4f >= %.4f", withoutFano.QualityScore, item.QualityScore)
	}
}
