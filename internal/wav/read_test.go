package wav

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestReadPCM16RoundTrip(t *testing.T) {
	want := []int16{0, 1, -1, 32767, -32768, 1234, -4321}
	var encoded bytes.Buffer
	if err := WritePCM16(&encoded, 12000, want); err != nil {
		t.Fatal(err)
	}
	gotRate, got, err := ReadPCM16(bytes.NewReader(encoded.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if gotRate != 12000 {
		t.Fatalf("sample rate = %d, want 12000", gotRate)
	}
	if len(got) != len(want) {
		t.Fatalf("sample count = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("sample %d = %d, want %d", i, got[i], want[i])
		}
	}
}

func TestReadPCM16SkipsUnknownChunk(t *testing.T) {
	var original bytes.Buffer
	if err := WritePCM16(&original, 12000, []int16{7, -9}); err != nil {
		t.Fatal(err)
	}
	wav := original.Bytes()
	// Insert a 4-byte JUNK chunk between WAVE and fmt.
	chunk := make([]byte, 12)
	copy(chunk[0:4], "JUNK")
	binary.LittleEndian.PutUint32(chunk[4:8], 4)
	copy(chunk[8:12], "test")
	combined := make([]byte, 0, len(wav)+len(chunk))
	combined = append(combined, wav[:12]...)
	combined = append(combined, chunk...)
	combined = append(combined, wav[12:]...)
	binary.LittleEndian.PutUint32(combined[4:8], uint32(len(combined)-8))

	rate, samples, err := ReadPCM16(bytes.NewReader(combined))
	if err != nil {
		t.Fatal(err)
	}
	if rate != 12000 || len(samples) != 2 || samples[0] != 7 || samples[1] != -9 {
		t.Fatalf("unexpected decoded WAV: rate=%d samples=%v", rate, samples)
	}
}

func TestReadPCM16RejectsInvalidFiles(t *testing.T) {
	cases := []struct {
		name string
		data []byte
	}{
		{"empty", nil},
		{"short header", []byte("RIFF")},
		{"not RIFF", []byte("NOPE0000WAVE")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := ReadPCM16(bytes.NewReader(tc.data)); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestReadPCM16RejectsIncompleteTrailingChunkHeader(t *testing.T) {
	var encoded bytes.Buffer
	if err := WritePCM16(&encoded, 12000, []int16{1, 2}); err != nil {
		t.Fatal(err)
	}
	data := append([]byte(nil), encoded.Bytes()...)
	data = append(data, 1, 2, 3)
	binary.LittleEndian.PutUint32(data[4:8], uint32(len(data)-8))
	if _, _, err := ReadPCM16(bytes.NewReader(data)); err == nil {
		t.Fatal("expected incomplete trailing chunk error")
	}
}

func TestReadPCM16RejectsStereo(t *testing.T) {
	var encoded bytes.Buffer
	if err := WritePCM16(&encoded, 12000, []int16{1, 2}); err != nil {
		t.Fatal(err)
	}
	data := append([]byte(nil), encoded.Bytes()...)
	binary.LittleEndian.PutUint16(data[22:24], 2)
	binary.LittleEndian.PutUint32(data[4:8], uint32(len(data)-8))
	if _, _, err := ReadPCM16(bytes.NewReader(data)); err == nil {
		t.Fatal("expected stereo WAV to be rejected")
	}
}
