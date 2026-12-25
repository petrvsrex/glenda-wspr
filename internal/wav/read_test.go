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

func TestReadPCM16AcceptsFinalOddChunkPadOutsideRIFFSize(t *testing.T) {
	var original bytes.Buffer
	wantSamples := []int16{123, -456, 789}
	if err := WritePCM16(&original, 12000, wantSamples); err != nil {
		t.Fatal(err)
	}

	// Append a final LIST chunk with an odd-sized payload and its physical
	// pad byte. Model recorders that include the pad in the file but omit it
	// from the RIFF size field.
	listChunk := make([]byte, 8+129+1)
	copy(listChunk[0:4], "LIST")
	binary.LittleEndian.PutUint32(listChunk[4:8], 129)
	for i := 0; i < 129; i++ {
		listChunk[8+i] = byte(i)
	}
	listChunk[len(listChunk)-1] = 0

	wav := append(append([]byte(nil), original.Bytes()...), listChunk...)
	// Correct RIFF size would be len(wav)-8. Deliberately omit the final
	// one-byte chunk pad from the declared size, as in the field recording.
	binary.LittleEndian.PutUint32(wav[4:8], uint32(len(wav)-9))

	rate, gotSamples, err := ReadPCM16(bytes.NewReader(wav))
	if err != nil {
		t.Fatalf("ReadPCM16 rejected terminal pad compatibility case: %v", err)
	}
	if rate != 12000 {
		t.Fatalf("sample rate = %d, want 12000", rate)
	}
	if len(gotSamples) != len(wantSamples) {
		t.Fatalf("sample count = %d, want %d", len(gotSamples), len(wantSamples))
	}
	for i := range wantSamples {
		if gotSamples[i] != wantSamples[i] {
			t.Errorf("sample %d = %d, want %d", i, gotSamples[i], wantSamples[i])
		}
	}
}

func TestReadPCM16RejectsExtraBytesAfterTerminalPad(t *testing.T) {
	var original bytes.Buffer
	if err := WritePCM16(&original, 12000, []int16{1, 2}); err != nil {
		t.Fatal(err)
	}
	listChunk := make([]byte, 8+3+1)
	copy(listChunk[0:4], "LIST")
	binary.LittleEndian.PutUint32(listChunk[4:8], 3)
	wav := append(append([]byte(nil), original.Bytes()...), listChunk...)
	wav = append(wav, 0xAA) // An unrelated byte after the pad must not be accepted.
	binary.LittleEndian.PutUint32(wav[4:8], uint32(len(wav)-10))

	if _, _, err := ReadPCM16(bytes.NewReader(wav)); err == nil {
		t.Fatal("expected extra data after terminal pad to be rejected")
	}
}

func TestReadPCM16RejectsMissingFinalOddChunkPad(t *testing.T) {
	var original bytes.Buffer
	if err := WritePCM16(&original, 12000, []int16{1, 2}); err != nil {
		t.Fatal(err)
	}
	listChunk := make([]byte, 8+3) // Deliberately omit the required pad byte.
	copy(listChunk[0:4], "LIST")
	binary.LittleEndian.PutUint32(listChunk[4:8], 3)
	wav := append(append([]byte(nil), original.Bytes()...), listChunk...)
	binary.LittleEndian.PutUint32(wav[4:8], uint32(len(wav)-8))

	if _, _, err := ReadPCM16(bytes.NewReader(wav)); err == nil {
		t.Fatal("expected missing terminal pad to be rejected")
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
