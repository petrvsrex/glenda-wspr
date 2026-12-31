package main

import (
	"fmt"
	"os"

	"github.com/petrvsrex/glenda-wspr/internal/audio"
	"github.com/petrvsrex/glenda-wspr/internal/wav"
)

// Keep the contiguous decoder input bounded on older targets. The streaming
// source itself does not need to load the complete WAV file into memory.
const maxDecoderPCM16Samples = (64 << 20) / 2

// readPCM16WAVFile adapts the block-oriented WAV source to the current
// slice-based decoder APIs. Decoders can move to incremental consumption
// independently; this compatibility boundary is the only full-file collector.
func readPCM16WAVFile(filename string) (int, []int16, error) {
	file, err := os.Open(filename)
	if err != nil {
		return 0, nil, fmt.Errorf("open %q: %w", filename, err)
	}

	source, err := wav.NewPCM16Reader(file)
	if err != nil {
		_ = file.Close()
		return 0, nil, fmt.Errorf("read %q: %w", filename, err)
	}
	if source.SampleCount() > maxDecoderPCM16Samples {
		_ = file.Close()
		return 0, nil, fmt.Errorf("WAV %q exceeds the %d-byte decoder input limit", filename, maxDecoderPCM16Samples*2)
	}

	samples := make([]int16, 0, int(source.SampleCount()))
	_, readErr := audio.ProcessPCM16(source, audio.DefaultPCM16BlockSize, func(block []int16) error {
		samples = append(samples, block...)
		return nil
	})
	closeErr := file.Close()
	if readErr != nil {
		return 0, nil, fmt.Errorf("read %q: %w", filename, readErr)
	}
	if closeErr != nil {
		return 0, nil, fmt.Errorf("close %q: %w", filename, closeErr)
	}

	return int(source.SampleRate()), samples, nil
}
