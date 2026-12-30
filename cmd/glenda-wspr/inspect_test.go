package main

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/petrvsrex/glenda-wspr/internal/audio"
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

	const target = -24.0
	report, err := buildAudioDiagnosticsReport(filename, target)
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
	if report.TargetRMSDBFS != target {
		t.Errorf("target RMS = %.1f dBFS, want %.1f", report.TargetRMSDBFS, target)
	}
	if want := audio.LevelScore(report.Metrics.RMS, target); report.LevelScore != want {
		t.Errorf("level score = %d, want %d", report.LevelScore, want)
	}
	if want := audio.LevelStatus(report.LevelScore); report.LevelStatus != want {
		t.Errorf("level status = %q, want %q", report.LevelStatus, want)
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
		LevelScore:      50,
		LevelStatus:     "near target",
		TargetRMSDBFS:   -24,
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
		"50/100",
		"[==========#----------]",
		"near target",
		"0 too quiet | 50 target | 100 too loud",
		"-24.0 dBFS",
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
		Input:         "recording.wav",
		Format:        "PCM",
		Channels:      1,
		SampleRate:    12000,
		LevelScore:    50,
		LevelStatus:   "near target",
		TargetRMSDBFS: -24,
	}
	var output bytes.Buffer
	if err := writeAudioDiagnosticsReport(&output, report, true); err != nil {
		t.Fatal(err)
	}
	var decoded audioDiagnosticsReport
	if err := json.Unmarshal(output.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Input != report.Input || decoded.SampleRate != report.SampleRate ||
		decoded.LevelScore != 50 || decoded.TargetRMSDBFS != -24 || decoded.LevelStatus != "near target" {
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

func TestFormatLevelBar(t *testing.T) {
	cases := []struct {
		score int
		want  string
	}{
		{score: 0, want: "[#---------|----------]"},
		{score: 50, want: "[==========#----------]"},
		{score: 100, want: "[==========|=========#]"},
		{score: -10, want: "[#---------|----------]"},
		{score: 110, want: "[==========|=========#]"},
	}
	for _, test := range cases {
		if got := formatLevelBar(test.score); got != test.want {
			t.Errorf("formatLevelBar(%d) = %q, want %q", test.score, got, test.want)
		}
	}
}

func TestRunInspectRejectsInvalidTarget(t *testing.T) {
	for _, target := range []string{"0", "1", "NaN", "+Inf"} {
		if err := runInspect([]string{"-input", "unused.wav", "-target-rms-dbfs", target}); err == nil {
			t.Errorf("runInspect accepted invalid target %q", target)
		}
	}
}
