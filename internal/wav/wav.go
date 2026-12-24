// Package wav writes the small PCM WAV subset used by glenda-wspr.
package wav

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
)

const HeaderSize = 44

// WritePCM16 writes mono, signed 16-bit PCM samples as a RIFF/WAVE file.
func WritePCM16(w io.Writer, sampleRate uint32, samples []int16) error {
	if sampleRate == 0 {
		return errors.New("sample rate must be greater than zero")
	}
	if uint64(len(samples))*2 > math.MaxUint32-36 {
		return errors.New("WAV data is too large for a RIFF file")
	}

	dataSize := uint32(len(samples) * 2)
	byteRate := sampleRate * 2
	if byteRate/2 != sampleRate {
		return errors.New("sample rate is too large")
	}

	header := make([]byte, HeaderSize)
	copy(header[0:4], "RIFF")
	binary.LittleEndian.PutUint32(header[4:8], 36+dataSize)
	copy(header[8:12], "WAVE")
	copy(header[12:16], "fmt ")
	binary.LittleEndian.PutUint32(header[16:20], 16) // PCM fmt chunk size
	binary.LittleEndian.PutUint16(header[20:22], 1)  // PCM format
	binary.LittleEndian.PutUint16(header[22:24], 1)  // mono
	binary.LittleEndian.PutUint32(header[24:28], sampleRate)
	binary.LittleEndian.PutUint32(header[28:32], byteRate)
	binary.LittleEndian.PutUint16(header[32:34], 2)  // block align
	binary.LittleEndian.PutUint16(header[34:36], 16) // bits per sample
	copy(header[36:40], "data")
	binary.LittleEndian.PutUint32(header[40:44], dataSize)

	if err := writeAll(w, header); err != nil {
		return fmt.Errorf("write WAV header: %w", err)
	}

	// Use a small reusable buffer instead of allocating a second copy of the
	// complete audio payload. This also keeps peak memory low on older systems.
	const samplesPerBuffer = 4096
	buf := make([]byte, samplesPerBuffer*2)
	for offset := 0; offset < len(samples); {
		count := len(samples) - offset
		if count > samplesPerBuffer {
			count = samplesPerBuffer
		}
		for i := 0; i < count; i++ {
			binary.LittleEndian.PutUint16(buf[i*2:i*2+2], uint16(samples[offset+i]))
		}
		if err := writeAll(w, buf[:count*2]); err != nil {
			return fmt.Errorf("write WAV samples: %w", err)
		}
		offset += count
	}
	return nil
}

func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if n > 0 {
			data = data[n:]
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
	}
	return nil
}
