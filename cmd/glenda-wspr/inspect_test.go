package main

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/petrvsrex/glenda-wspr/internal/wav"
)

func TestBuildAudioDiagnosticsReport(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "levels.wav")
	samples := []int16{0, 16384, -16384, 32767, -32768}
	file, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}
	if err := wav.WritePCM16(file, 44100, samples); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	report, err := buildAudioDiagnosticsReport(filename)
	if err != nil {
		t.Fatal(err)
	}
	if report.SampleRate != 44100 || report.Channels != 1 || report.BitsPerSample != 16 {
		t.Fatalf("unexpected format metadata: %+v", report)
	}
	if report.Metrics.SampleCount != uint64(len(samples)) {
		t.Fatalf("sample count = %d, want %d", report.Metrics.SampleCount, len(samples))
	}
	if math.Abs(report.DurationSeconds-float64(len(samples))/44100) > 1e-12 {
		t.Fatalf("duration = %.12f, want %.12f", report.DurationSeconds, float64(len(samples))/44100)
	}
	if report.Metrics.Peak != 1 {
		t.Errorf("peak = %.12f, want 1", report.Metrics.Peak)
	}
	if report.Metrics.ClipRatio != 0.4 {
		t.Errorf("clip ratio = %.12f, want 0.4", report.Metrics.ClipRatio)
	}
}

func TestWriteAudioDiagnosticsReportText(t *testing.T) {
	report := audioDiagnosticsReport{
		Input:           "recording.wav",
		Format:          "PCM",
		Channels:        1,
		BitsPerSample:   16,
		SampleRate:      12000,
		DurationSeconds: 1.5,
	}
	var output bytes.Buffer
	if err := writeAudioDiagnosticsReport(&output, report, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"recording.wav",
		"mono PCM16",
		"12000 Hz",
		"1.500 s",
		"-Inf dBFS",
		"samples at PCM full scale",
	} {
		if !strings.Contains(output.String(), want) {
			t.Errorf("text output does not contain %q:\n%s", want, output.String())
		}
	}
}

func TestWriteAudioDiagnosticsReportJSON(t *testing.T) {
	report := audioDiagnosticsReport{
		Input:      "recording.wav",
		Format:     "PCM",
		Channels:   1,
		SampleRate: 12000,
	}
	var output bytes.Buffer
	if err := writeAudioDiagnosticsReport(&output, report, true); err != nil {
		t.Fatal(err)
	}
	var decoded audioDiagnosticsReport
	if err := json.Unmarshal(output.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Input != report.Input || decoded.SampleRate != report.SampleRate {
		t.Fatalf("decoded JSON report = %+v, want %+v", decoded, report)
	}
}

func TestFormatDBFS(t *testing.T) {
	if got := formatDBFS(0); got != "-Inf dBFS" {
		t.Errorf("formatDBFS(0) = %q, want -Inf dBFS", got)
	}
	if got := formatDBFS(1); got != "0.00 dBFS" {
		t.Errorf("formatDBFS(1) = %q, want 0.00 dBFS", got)
	}
	if got := formatDBFS(0.5); got != "-6.02 dBFS" {
		t.Errorf("formatDBFS(0.5) = %q, want -6.02 dBFS", got)
	}
}
