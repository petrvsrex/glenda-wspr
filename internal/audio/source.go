package audio

import (
	"errors"
	"fmt"
	"io"
)

// DefaultPCM16BlockSize is the normal number of samples requested per read.
const DefaultPCM16BlockSize = 4096

// PCM16Source supplies mono, signed 16-bit PCM samples at SampleRate().
// ReadSamples follows the io.Reader convention: it may return both samples
// and an error, and returns io.EOF when the source is exhausted.
type PCM16Source interface {
	SampleRate() uint32
	ReadSamples(dst []int16) (int, error)
}

// ProcessPCM16 reads a source in bounded blocks and synchronously passes each
// non-empty block to consume. The block is reused, so consume must finish with
// it before returning and must copy samples it needs to retain.
//
// The returned count is the number of samples read from the source. If consume
// returns an error, the count includes the block passed to that call.
func ProcessPCM16(source PCM16Source, blockSize int, consume func([]int16) error) (uint64, error) {
	if source == nil {
		return 0, errors.New("PCM16 source is nil")
	}
	if blockSize <= 0 {
		return 0, errors.New("PCM16 block size must be greater than zero")
	}
	if consume == nil {
		return 0, errors.New("PCM16 consumer is nil")
	}

	block := make([]int16, blockSize)
	var total uint64
	emptyReads := 0

	for {
		n, readErr := source.ReadSamples(block)
		if n < 0 || n > len(block) {
			return total, fmt.Errorf("PCM16 source returned invalid sample count %d for block size %d", n, len(block))
		}

		if n > 0 {
			start := total
			total += uint64(n)
			emptyReads = 0
			if err := consume(block[:n]); err != nil {
				return total, fmt.Errorf("process PCM16 block starting at sample %d: %w", start, err)
			}
		}

		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return total, nil
			}
			return total, fmt.Errorf("read PCM16 source after %d samples: %w", total, readErr)
		}

		if n == 0 {
			emptyReads++
			if emptyReads >= 100 {
				return total, fmt.Errorf("PCM16 source made no progress after %d samples: %w", total, io.ErrNoProgress)
			}
		}
	}
}
