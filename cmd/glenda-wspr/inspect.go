package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"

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
	Metrics         audio.Metrics `json:"metrics"`
}

// runInspect reports audio levels for a supported mono PCM16 WAV file.
func runInspect(args []string) error {
	fs := flag.NewFlagSet("inspect", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	input := fs.String("input", "", "input WAV file (mono signed PCM16; any sample rate)")
	jsonOutput := fs.Bool("json", false, "emit machine-readable JSON")
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage:\n  glenda-wspr inspect -input FILE [-json]\n\nOptions:\n")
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

	report, err := buildAudioDiagnosticsReport(*input)
	if err != nil {
		return err
	}
	return writeAudioDiagnosticsReport(os.Stdout, report, *jsonOutput)
}

func buildAudioDiagnosticsReport(filename string) (audioDiagnosticsReport, error) {
	file, err := os.Open(filename)
	if err != nil {
		return audioDiagnosticsReport{}, fmt.Errorf("open %q: %w", filename, err)
	}

	sampleRate, samples, readErr := wav.ReadPCM16(file)
	closeErr := file.Close()
	if readErr != nil {
		return audioDiagnosticsReport{}, fmt.Errorf("read %q: %w", filename, readErr)
	}
	if closeErr != nil {
		return audioDiagnosticsReport{}, fmt.Errorf("close %q: %w", filename, closeErr)
	}

	var meter audio.Meter
	meter.Process(samples)

	return audioDiagnosticsReport{
		Input:           filename,
		Format:          "PCM",
		Channels:        1,
		BitsPerSample:   16,
		SampleRate:      sampleRate,
		DurationSeconds: float64(len(samples)) / float64(sampleRate),
		Metrics:         meter.Snapshot(),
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
