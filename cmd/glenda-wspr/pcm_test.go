package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/petrvsrex/glenda-wspr/internal/wav"
)

func TestReadPCM16WAVFileUsesPCMSource(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "source.wav")
	want := []int16{0, 1, -1, 1234, -4321, 32767, -32768}
	file, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}
	if err := wav.WritePCM16(file, 12000, want); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	rate, got, err := readPCM16WAVFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	if rate != 12000 {
		t.Errorf("sample rate = %d, want 12000", rate)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("samples = %v, want %v", got, want)
	}
}

func TestReadPCM16WAVFileRejectsOversizedDecoderInput(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "oversized.wav")
	file, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}
	// A sparse file is sufficient: the header advertises an oversized data
	// chunk, so the helper should reject it before attempting to read samples.
	header := make([]byte, wav.HeaderSize)
	copy(header[0:4], "RIFF")
	copy(header[8:12], "WAVE")
	copy(header[12:16], "fmt ")
	header[16] = 16
	header[20] = 1
	header[22] = 1
	header[24] = 0xE0
	header[25] = 0x2E
	header[26] = 0
	header[27] = 0
	header[32] = 2
	header[34] = 16
	copy(header[36:40], "data")
	// 64 MiB + one sample, which exceeds the existing whole-file guard.
	dataSize := uint32((64 << 20) + 2)
	header[40] = byte(dataSize)
	header[41] = byte(dataSize >> 8)
	header[42] = byte(dataSize >> 16)
	header[43] = byte(dataSize >> 24)
	riffSize := uint32(36) + dataSize
	header[4] = byte(riffSize)
	header[5] = byte(riffSize >> 8)
	header[6] = byte(riffSize >> 16)
	header[7] = byte(riffSize >> 24)
	if _, err := file.Write(header); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Truncate(int64(wav.HeaderSize) + int64(dataSize)); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	if _, _, err := readPCM16WAVFile(filename); err == nil {
		t.Fatal("oversized WAV was accepted")
	}
}
