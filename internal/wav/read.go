package wav

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const maxWAVBytes = 64 << 20

// ReadPCM16 reads a RIFF/WAVE file containing uncompressed, mono, signed
// 16-bit little-endian PCM. Unknown RIFF chunks are skipped. The returned
// samples are independent of the input buffer.
//
// The reader intentionally supports a small, well-defined WAV subset. It does
// not accept IEEE float, compressed audio, stereo, or extensible WAV formats.
func ReadPCM16(r io.Reader) (uint32, []int16, error) {
	if r == nil {
		return 0, nil, errors.New("nil WAV reader")
	}

	data, err := io.ReadAll(io.LimitReader(r, maxWAVBytes+1))
	if err != nil {
		return 0, nil, fmt.Errorf("read WAV: %w", err)
	}
	if len(data) > maxWAVBytes {
		return 0, nil, fmt.Errorf("WAV exceeds the %d-byte safety limit", maxWAVBytes)
	}
	if len(data) < 12 {
		return 0, nil, errors.New("WAV header is truncated")
	}
	if !bytes.Equal(data[0:4], []byte("RIFF")) || !bytes.Equal(data[8:12], []byte("WAVE")) {
		return 0, nil, errors.New("input is not a RIFF/WAVE file")
	}

	riffSize := uint64(binary.LittleEndian.Uint32(data[4:8]))
	riffEnd := riffSize + 8
	if riffEnd < 12 || riffEnd > uint64(len(data)) {
		return 0, nil, errors.New("RIFF chunk size is invalid or truncated")
	}

	var sampleRate uint32
	var channels uint16
	var audioFormat uint16
	var bitsPerSample uint16
	var blockAlign uint16
	var formatFound bool
	var pcmData []byte
	var dataFound bool
	var terminalPadOutsideRIFF bool

	offset := uint64(12)
	for offset+8 <= riffEnd {
		chunkID := data[offset : offset+4]
		chunkSize := uint64(binary.LittleEndian.Uint32(data[offset+4 : offset+8]))
		bodyStart := offset + 8
		bodyEnd := bodyStart + chunkSize
		if bodyEnd < bodyStart || bodyEnd > riffEnd {
			return 0, nil, fmt.Errorf("WAV chunk %.4q exceeds RIFF boundary", chunkID)
		}

		switch string(chunkID) {
		case "fmt ":
			if formatFound {
				return 0, nil, errors.New("WAV contains multiple fmt chunks")
			}
			if chunkSize < 16 {
				return 0, nil, errors.New("WAV fmt chunk is shorter than 16 bytes")
			}
			fmtData := data[bodyStart:bodyEnd]
			audioFormat = binary.LittleEndian.Uint16(fmtData[0:2])
			channels = binary.LittleEndian.Uint16(fmtData[2:4])
			sampleRate = binary.LittleEndian.Uint32(fmtData[4:8])
			blockAlign = binary.LittleEndian.Uint16(fmtData[12:14])
			bitsPerSample = binary.LittleEndian.Uint16(fmtData[14:16])
			formatFound = true
		case "data":
			if dataFound {
				return 0, nil, errors.New("WAV contains multiple data chunks")
			}
			pcmData = data[bodyStart:bodyEnd]
			dataFound = true
		}

		next := bodyEnd
		if chunkSize&1 != 0 {
			next++ // RIFF chunks with odd sizes have one pad byte.
		}
		if next > riffEnd {
			// Some recorders write the final odd-sized RIFF chunk's required
			// pad byte to the file, but omit that byte from the RIFF size field.
			// Accept only this precise terminal case: the chunk data ends at
			// riffEnd, exactly one physical pad byte follows, and that byte is
			// the final byte in the file. Do not forgive arbitrary trailing data.
			terminalPadOutsideRIFF = chunkSize&1 != 0 &&
				bodyEnd == riffEnd &&
				next == riffEnd+1 &&
				uint64(len(data)) == next
			if !terminalPadOutsideRIFF {
				return 0, nil, errors.New("WAV chunk padding exceeds RIFF boundary")
			}
		}
		offset = next
	}
	if offset != riffEnd && !terminalPadOutsideRIFF {
		return 0, nil, errors.New("WAV contains an incomplete trailing chunk header")
	}

	if !formatFound {
		return 0, nil, errors.New("WAV fmt chunk not found")
	}
	if !dataFound {
		return 0, nil, errors.New("WAV data chunk not found")
	}
	if audioFormat != 1 {
		return 0, nil, fmt.Errorf("unsupported WAV audio format %d: only PCM is supported", audioFormat)
	}
	if channels != 1 {
		return 0, nil, fmt.Errorf("unsupported WAV channel count %d: mono is required", channels)
	}
	if bitsPerSample != 16 || blockAlign != 2 {
		return 0, nil, fmt.Errorf("unsupported WAV sample format: %d-bit, block align %d; 16-bit PCM is required", bitsPerSample, blockAlign)
	}
	if sampleRate == 0 {
		return 0, nil, errors.New("WAV sample rate must be greater than zero")
	}
	if len(pcmData)%2 != 0 {
		return 0, nil, errors.New("WAV PCM data has an incomplete 16-bit sample")
	}

	sampleCount := len(pcmData) / 2
	samples := make([]int16, sampleCount)
	for i := range samples {
		samples[i] = int16(binary.LittleEndian.Uint16(pcmData[i*2 : i*2+2]))
	}
	return sampleRate, samples, nil
}
