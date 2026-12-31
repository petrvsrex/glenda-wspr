package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"strings"

	"github.com/petrvsrex/glenda-wspr/internal/audio"
	"github.com/petrvsrex/glenda-wspr/internal/wav"
)

type audioDiagnosticsReport struct {
	Input           string        `json:"input"`
	Format          string        `json:"format"`
	Channels        int           `json:"channels"`
	BitsPerSample   int           `json:"bits_per_sample"`
	SampleRate      uint32        `json:"sample_rate_hz"`
	DurationSeconds float64       `json:"duration_seconds"`
	LevelScore      int           `json:"level_score"`
	LevelStatus     string        `json:"level_status"`
	TargetRMSDBFS   float64       `json:"target_rms_dbfs"`
	Metrics         audio.Metrics `json:"metrics"`
}

// runInspect reports audio levels for a supported mono PCM16 WAV file.
func runInspect(args []string) error {
	fs := flag.NewFlagSet("inspect", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	input := fs.String("input", "", "input WAV file (mono signed PCM16; any sample rate)")
	targetRMSDBFS := fs.Float64("target-rms-dbfs", audio.DefaultTargetRMSDBFS, "reference RMS level in dBFS (default -24; score 50 means on target)")
	jsonOutput := fs.Bool("json", false, "emit machine-readable JSON")
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage:\n  glenda-wspr inspect -input FILE [-target-rms-dbfs DBFS] [-json]\n\nOptions:\n")
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("unexpected positional arguments; see -help")
	}
	if *input == "" {
		return errors.New("-input is required; see -help")
	}
	if math.IsNaN(*targetRMSDBFS) || math.IsInf(*targetRMSDBFS, 0) || *targetRMSDBFS >= 0 {
		return errors.New("-target-rms-dbfs must be a finite value below 0")
	}

	report, err := buildAudioDiagnosticsReport(*input, *targetRMSDBFS)
	if err != nil {
		return err
	}
	return writeAudioDiagnosticsReport(os.Stdout, report, *jsonOutput)
}

func buildAudioDiagnosticsReport(filename string, targetRMSDBFS float64) (audioDiagnosticsReport, error) {
	file, err := os.Open(filename)
	if err != nil {
		return audioDiagnosticsReport{}, fmt.Errorf("open %q: %w", filename, err)
	}

	source, readErr := wav.NewPCM16Reader(file)
	if readErr != nil {
		_ = file.Close()
		return audioDiagnosticsReport{}, fmt.Errorf("read %q: %w", filename, readErr)
	}

	var meter audio.Meter
	sampleCount, processErr := audio.ProcessPCM16(source, audio.DefaultPCM16BlockSize, func(block []int16) error {
		meter.Process(block)
		return nil
	})
	closeErr := file.Close()
	if processErr != nil {
		return audioDiagnosticsReport{}, fmt.Errorf("read %q: %w", filename, processErr)
	}
	if closeErr != nil {
		return audioDiagnosticsReport{}, fmt.Errorf("close %q: %w", filename, closeErr)
	}

	metrics := meter.Snapshot()
	score := audio.LevelScore(metrics.RMS, targetRMSDBFS)
	sampleRate := source.SampleRate()

	return audioDiagnosticsReport{
		Input:           filename,
		Format:          "PCM",
		Channels:        1,
		BitsPerSample:   16,
		SampleRate:      sampleRate,
		DurationSeconds: float64(sampleCount) / float64(sampleRate),
		LevelScore:      score,
		LevelStatus:     audio.LevelStatus(score),
		TargetRMSDBFS:   targetRMSDBFS,
		Metrics:         metrics,
	}, nil
}

func writeAudioDiagnosticsReport(w io.Writer, report audioDiagnosticsReport, jsonOutput bool) error {
	if jsonOutput {
		encoder := json.NewEncoder(w)
		encoder.SetIndent("", "  ")
		return encoder.Encode(report)
	}

	if _, err := fmt.Fprintf(w, "Audio diagnostics\n"); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "Input:          %s\n", report.Input); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "Format:         mono %s%d\n", report.Format, report.BitsPerSample); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "Sample rate:    %d Hz\n", report.SampleRate); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "Duration:       %.3f s\n", report.DurationSeconds); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "Samples:        %d\n", report.Metrics.SampleCount); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "Input level:    %3d/100 %s (%s)\n", report.LevelScore, formatLevelBar(report.LevelScore), report.LevelStatus); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "Scale:          0 too quiet | 50 target | 100 too loud\n"); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "Target RMS:     %+.1f dBFS\n", report.TargetRMSDBFS); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "Peak:           %s\n", formatDBFS(report.Metrics.Peak)); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "RMS:            %s\n", formatDBFS(report.Metrics.RMS)); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "DC offset:      %+.6f FS\n", report.Metrics.DCOffset); err != nil {
		return err
	}
	_, err := fmt.Fprintf(w, "Clipping:       %.4f%% (samples at PCM full scale)\n", report.Metrics.ClipRatio*100)
	return err
}

func formatDBFS(amplitude float64) string {
	if amplitude <= 0 {
		return "-Inf dBFS"
	}
	return fmt.Sprintf("%.2f dBFS", 20*math.Log10(amplitude))
}

// formatLevelBar renders a compact ASCII scale with a marker at the
// current score and a reference tick at the target (50).
func formatLevelBar(score int) string {
	const width = 20
	if score < 0 {
		score = 0
	}
	if score > 100 {
		score = 100
	}
	position := int(math.Round(float64(score) * width / 100))
	var bar strings.Builder
	bar.Grow(width + 3)
	bar.WriteByte('[')
	for index := 0; index <= width; index++ {
		switch {
		case index == position:
			bar.WriteByte('#')
		case index == width/2:
			bar.WriteByte('|')
		case index < position:
			bar.WriteByte('=')
		default:
			bar.WriteByte('-')
		}
	}
	bar.WriteByte(']')
	return bar.String()
}
