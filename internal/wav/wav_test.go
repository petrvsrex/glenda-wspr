package wav

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestWritePCM16Header(t *testing.T) {
	var b bytes.Buffer
	samples := []int16{0, 1, -1, 32767, -32768}
	if err := WritePCM16(&b, 12000, samples); err != nil {
		t.Fatal(err)
	}
	data := b.Bytes()
	if len(data) != HeaderSize+len(samples)*2 {
		t.Fatalf("file length = %d", len(data))
	}
	if string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" || string(data[36:40]) != "data" {
		t.Fatal("invalid RIFF/WAVE header")
	}
	if got := binary.LittleEndian.Uint32(data[24:28]); got != 12000 {
		t.Fatalf("sample rate = %d, want 12000", got)
	}
	if got := binary.LittleEndian.Uint32(data[40:44]); got != 10 {
		t.Fatalf("data size = %d, want 10", got)
	}
	if got := int16(binary.LittleEndian.Uint16(data[46:48])); got != 1 {
		t.Fatalf("second sample = %d, want 1", got)
	}
}
