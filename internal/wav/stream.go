package wav

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// PCM16Reader reads the mono, signed PCM16 data chunk of a RIFF/WAVE file
// incrementally. The underlying reader must support seeking so WAV metadata
// chunks can be scanned without buffering the audio payload.
//
// The caller retains ownership of the underlying reader and must close it.
type PCM16Reader struct {
	reader         io.ReadSeeker
	sampleRate     uint32
	sampleCount    uint64
	remainingBytes uint64
	byteBuffer     []byte
}

// NewPCM16Reader opens a streaming reader for the supported RIFF/WAVE subset.
// It accepts PCM format 1, mono, signed 16-bit little-endian samples. The fmt
// and data chunks may occur in either order; unknown chunks are skipped.
func NewPCM16Reader(reader io.ReadSeeker) (*PCM16Reader, error) {
	if reader == nil {
		return nil, errors.New("nil WAV reader")
	}

	fileSize, err := reader.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, fmt.Errorf("seek WAV end: %w", err)
	}
	if fileSize < 12 {
		return nil, errors.New("WAV header is truncated")
	}
	if _, err := reader.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("seek WAV start: %w", err)
	}

	var header [12]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, fmt.Errorf("read WAV header: %w", err)
	}
	if string(header[0:4]) != "RIFF" || string(header[8:12]) != "WAVE" {
		return nil, errors.New("input is not a RIFF/WAVE file")
	}

	riffSize := uint64(binary.LittleEndian.Uint32(header[4:8]))
	riffEnd := riffSize + 8
	if riffEnd < 12 || riffEnd > uint64(fileSize) {
		return nil, errors.New("RIFF chunk size is invalid or truncated")
	}

	var sampleRate uint32
	var channels uint16
	var audioFormat uint16
	var bitsPerSample uint16
	var blockAlign uint16
	var formatFound bool
	var dataFound bool
	var dataOffset uint64
	var dataSize uint64
	var terminalPadOutsideRIFF bool

	offset := uint64(12)
	for offset+8 <= riffEnd {
		if _, err := reader.Seek(int64(offset), io.SeekStart); err != nil {
			return nil, fmt.Errorf("seek WAV chunk: %w", err)
		}

		var chunkHeader [8]byte
		if _, err := io.ReadFull(reader, chunkHeader[:]); err != nil {
			return nil, fmt.Errorf("read WAV chunk header: %w", err)
		}
		chunkID := string(chunkHeader[0:4])
		chunkSize := uint64(binary.LittleEndian.Uint32(chunkHeader[4:8]))
		bodyStart := offset + 8
		bodyEnd := bodyStart + chunkSize
		if bodyEnd < bodyStart || bodyEnd > riffEnd {
			return nil, fmt.Errorf("WAV chunk %.4q exceeds RIFF boundary", chunkID)
		}

		switch chunkID {
		case "fmt ":
			if formatFound {
				return nil, errors.New("WAV contains multiple fmt chunks")
			}
			if chunkSize < 16 {
				return nil, errors.New("WAV fmt chunk is shorter than 16 bytes")
			}
			if _, err := reader.Seek(int64(bodyStart), io.SeekStart); err != nil {
				return nil, fmt.Errorf("seek WAV fmt chunk: %w", err)
			}
			var fmtData [16]byte
			if _, err := io.ReadFull(reader, fmtData[:]); err != nil {
				return nil, fmt.Errorf("read WAV fmt chunk: %w", err)
			}
			audioFormat = binary.LittleEndian.Uint16(fmtData[0:2])
			channels = binary.LittleEndian.Uint16(fmtData[2:4])
			sampleRate = binary.LittleEndian.Uint32(fmtData[4:8])
			blockAlign = binary.LittleEndian.Uint16(fmtData[12:14])
			bitsPerSample = binary.LittleEndian.Uint16(fmtData[14:16])
			formatFound = true

		case "data":
			if dataFound {
				return nil, errors.New("WAV contains multiple data chunks")
			}
			dataOffset = bodyStart
			dataSize = chunkSize
			dataFound = true
		}

		next := bodyEnd
		if chunkSize&1 != 0 {
			next++
		}
		if next > riffEnd {
			// Some recorders place the final odd-sized chunk pad byte outside
			// the declared RIFF size. Accept only that exact terminal case.
			terminalPadOutsideRIFF = chunkSize&1 != 0 &&
				bodyEnd == riffEnd &&
				next == riffEnd+1 &&
				uint64(fileSize) == next
			if !terminalPadOutsideRIFF {
				return nil, errors.New("WAV chunk padding exceeds RIFF boundary")
			}
		}
		offset = next
	}

	if offset != riffEnd && !terminalPadOutsideRIFF {
		return nil, errors.New("WAV contains an incomplete trailing chunk header")
	}
	if !formatFound {
		return nil, errors.New("WAV fmt chunk not found")
	}
	if !dataFound {
		return nil, errors.New("WAV data chunk not found")
	}
	if audioFormat != 1 {
		return nil, fmt.Errorf("unsupported WAV audio format %d: only PCM is supported", audioFormat)
	}
	if channels != 1 {
		return nil, fmt.Errorf("unsupported WAV channel count %d: mono is required", channels)
	}
	if bitsPerSample != 16 || blockAlign != 2 {
		return nil, fmt.Errorf("unsupported WAV sample format: %d-bit, block align %d; 16-bit PCM is required", bitsPerSample, blockAlign)
	}
	if sampleRate == 0 {
		return nil, errors.New("WAV sample rate must be greater than zero")
	}
	if dataSize%2 != 0 {
		return nil, errors.New("WAV PCM data has an incomplete 16-bit sample")
	}
	if _, err := reader.Seek(int64(dataOffset), io.SeekStart); err != nil {
		return nil, fmt.Errorf("seek WAV data: %w", err)
	}

	return &PCM16Reader{
		reader:         reader,
		sampleRate:     sampleRate,
		sampleCount:    dataSize / 2,
		remainingBytes: dataSize,
	}, nil
}

// SampleRate returns the sample rate declared by the WAV fmt chunk.
func (r *PCM16Reader) SampleRate() uint32 {
	return r.sampleRate
}

// SampleCount returns the number of PCM16 samples declared by the WAV data chunk.
func (r *PCM16Reader) SampleCount() uint64 {
	return r.sampleCount
}

// ReadSamples reads up to len(dst) samples. It returns io.EOF after the data
// chunk has been consumed. A truncated data chunk returns the samples read
// together with io.ErrUnexpectedEOF.
func (r *PCM16Reader) ReadSamples(dst []int16) (int, error) {
	if len(dst) == 0 {
		return 0, nil
	}
	if r.remainingBytes == 0 {
		return 0, io.EOF
	}

	sampleCount := uint64(len(dst))
	available := r.remainingBytes / 2
	if sampleCount > available {
		sampleCount = available
	}
	bytesNeeded := int(sampleCount * 2)
	if cap(r.byteBuffer) < bytesNeeded {
		r.byteBuffer = make([]byte, bytesNeeded)
	} else {
		r.byteBuffer = r.byteBuffer[:bytesNeeded]
	}

	bytesRead, readErr := io.ReadFull(r.reader, r.byteBuffer)
	completeSamples := bytesRead / 2
	for i := 0; i < completeSamples; i++ {
		dst[i] = int16(binary.LittleEndian.Uint16(r.byteBuffer[i*2 : i*2+2]))
	}
	r.remainingBytes -= uint64(bytesRead)

	if bytesRead%2 != 0 {
		return completeSamples, fmt.Errorf("read WAV PCM samples: %w", io.ErrUnexpectedEOF)
	}
	if readErr != nil {
		if errors.Is(readErr, io.EOF) || errors.Is(readErr, io.ErrUnexpectedEOF) {
			return completeSamples, fmt.Errorf("read WAV PCM samples: %w", io.ErrUnexpectedEOF)
		}
		return completeSamples, fmt.Errorf("read WAV PCM samples: %w", readErr)
	}
	return completeSamples, nil
}
