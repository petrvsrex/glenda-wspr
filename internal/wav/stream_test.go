package wav

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"reflect"
	"testing"
)

func readPCM16ReaderAll(t *testing.T, reader *PCM16Reader, blockSize int) []int16 {
	t.Helper()
	buffer := make([]int16, blockSize)
	var samples []int16
	for {
		n, err := reader.ReadSamples(buffer)
		samples = append(samples, buffer[:n]...)
		if errors.Is(err, io.EOF) {
			return samples
		}
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			t.Fatal("PCM16Reader made no progress")
		}
	}
}

func TestPCM16ReaderReadsInBlocks(t *testing.T) {
	want := []int16{0, 1, -1, 32767, -32768, 1234, -4321}
	var encoded bytes.Buffer
	if err := WritePCM16(&encoded, 12000, want); err != nil {
		t.Fatal(err)
	}

	reader, err := NewPCM16Reader(bytes.NewReader(encoded.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if reader.SampleRate() != 12000 {
		t.Errorf("sample rate = %d, want 12000", reader.SampleRate())
	}
	if reader.SampleCount() != uint64(len(want)) {
		t.Errorf("sample count = %d, want %d", reader.SampleCount(), len(want))
	}
	if got := readPCM16ReaderAll(t, reader, 3); !reflect.DeepEqual(got, want) {
		t.Fatalf("streamed samples = %v, want %v", got, want)
	}
}

func TestPCM16ReaderSupportsDataBeforeFormatChunk(t *testing.T) {
	var encoded bytes.Buffer
	want := []int16{11, -22, 33}
	if err := WritePCM16(&encoded, 12000, want); err != nil {
		t.Fatal(err)
	}
	original := encoded.Bytes()
	reordered := append([]byte(nil), original[:12]...)
	reordered = append(reordered, original[36:]...) // data chunk first
	reordered = append(reordered, original[12:36]...) // fmt chunk second
	binary.LittleEndian.PutUint32(reordered[4:8], uint32(len(reordered)-8))

	reader, err := NewPCM16Reader(bytes.NewReader(reordered))
	if err != nil {
		t.Fatal(err)
	}
	if got := readPCM16ReaderAll(t, reader, 2); !reflect.DeepEqual(got, want) {
		t.Fatalf("streamed samples = %v, want %v", got, want)
	}
}

func TestPCM16ReaderSkipsUnknownChunks(t *testing.T) {
	var encoded bytes.Buffer
	want := []int16{7, -9}
	if err := WritePCM16(&encoded, 12000, want); err != nil {
		t.Fatal(err)
	}
	original := encoded.Bytes()
	chunk := make([]byte, 12)
	copy(chunk[0:4], "JUNK")
	binary.LittleEndian.PutUint32(chunk[4:8], 4)
	copy(chunk[8:12], "test")
	combined := append([]byte(nil), original[:12]...)
	combined = append(combined, chunk...)
	combined = append(combined, original[12:]...)
	binary.LittleEndian.PutUint32(combined[4:8], uint32(len(combined)-8))

	reader, err := NewPCM16Reader(bytes.NewReader(combined))
	if err != nil {
		t.Fatal(err)
	}
	if got := readPCM16ReaderAll(t, reader, 4); !reflect.DeepEqual(got, want) {
		t.Fatalf("streamed samples = %v, want %v", got, want)
	}
}

func TestPCM16ReaderAcceptsFinalOddChunkPadOutsideRIFFSize(t *testing.T) {
	var encoded bytes.Buffer
	want := []int16{123, -456, 789}
	if err := WritePCM16(&encoded, 12000, want); err != nil {
		t.Fatal(err)
	}

	listChunk := make([]byte, 8+129+1)
	copy(listChunk[0:4], "LIST")
	binary.LittleEndian.PutUint32(listChunk[4:8], 129)
	wavData := append(append([]byte(nil), encoded.Bytes()...), listChunk...)
	binary.LittleEndian.PutUint32(wavData[4:8], uint32(len(wavData)-9))

	reader, err := NewPCM16Reader(bytes.NewReader(wavData))
	if err != nil {
		t.Fatalf("NewPCM16Reader rejected terminal pad compatibility case: %v", err)
	}
	if got := readPCM16ReaderAll(t, reader, 5); !reflect.DeepEqual(got, want) {
		t.Fatalf("streamed samples = %v, want %v", got, want)
	}
}

func TestPCM16ReaderRejectsTruncatedRIFF(t *testing.T) {
	var encoded bytes.Buffer
	if err := WritePCM16(&encoded, 12000, []int16{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	data := encoded.Bytes()[:len(encoded.Bytes())-1]
	if _, err := NewPCM16Reader(bytes.NewReader(data)); err == nil {
		t.Fatal("expected truncated RIFF to be rejected")
	}
}

func TestPCM16ReaderReturnsEOFForEmptyData(t *testing.T) {
	var encoded bytes.Buffer
	if err := WritePCM16(&encoded, 12000, nil); err != nil {
		t.Fatal(err)
	}
	reader, err := NewPCM16Reader(bytes.NewReader(encoded.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	var buffer [8]int16
	if n, err := reader.ReadSamples(buffer[:]); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("ReadSamples on empty data = (%d, %v), want (0, EOF)", n, err)
	}
}
