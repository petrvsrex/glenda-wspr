package audio

import (
	"errors"
	"io"
	"reflect"
	"testing"
)

type testPCM16Source struct {
	rate             uint32
	samples          []int16
	maxRead          int
	eofWithFinalBlock bool
}

func (s *testPCM16Source) SampleRate() uint32 { return s.rate }

func (s *testPCM16Source) ReadSamples(dst []int16) (int, error) {
	if len(s.samples) == 0 {
		return 0, io.EOF
	}
	n := len(s.samples)
	if n > len(dst) {
		n = len(dst)
	}
	if s.maxRead > 0 && n > s.maxRead {
		n = s.maxRead
	}
	copy(dst, s.samples[:n])
	s.samples = s.samples[n:]
	if len(s.samples) == 0 && s.eofWithFinalBlock {
		return n, io.EOF
	}
	return n, nil
}

type stalledPCM16Source struct{}

func (stalledPCM16Source) SampleRate() uint32 { return 12000 }
func (stalledPCM16Source) ReadSamples([]int16) (int, error) {
	return 0, nil
}

type invalidPCM16Source struct {
	n int
}

func (s invalidPCM16Source) SampleRate() uint32 { return 12000 }
func (s invalidPCM16Source) ReadSamples([]int16) (int, error) {
	return s.n, nil
}

func TestProcessPCM16ProcessesBlocksUntilEOF(t *testing.T) {
	source := &testPCM16Source{
		rate:              12000,
		samples:           []int16{1, 2, 3, 4, 5},
		maxRead:           2,
		eofWithFinalBlock: true,
	}
	var got []int16
	var blockSizes []int
	count, err := ProcessPCM16(source, 3, func(block []int16) error {
		blockSizes = append(blockSizes, len(block))
		got = append(got, block...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if source.SampleRate() != 12000 {
		t.Errorf("sample rate = %d, want 12000", source.SampleRate())
	}
	if count != 5 {
		t.Errorf("sample count = %d, want 5", count)
	}
	if !reflect.DeepEqual(got, []int16{1, 2, 3, 4, 5}) {
		t.Errorf("processed samples = %v, want [1 2 3 4 5]", got)
	}
	if !reflect.DeepEqual(blockSizes, []int{2, 2, 1}) {
		t.Errorf("block sizes = %v, want [2 2 1]", blockSizes)
	}
}

func TestProcessPCM16RejectsInvalidArguments(t *testing.T) {
	source := &testPCM16Source{rate: 12000}
	consume := func([]int16) error { return nil }

	if _, err := ProcessPCM16(nil, 8, consume); err == nil {
		t.Error("nil source was accepted")
	}
	if _, err := ProcessPCM16(source, 0, consume); err == nil {
		t.Error("zero block size was accepted")
	}
	if _, err := ProcessPCM16(source, 8, nil); err == nil {
		t.Error("nil consumer was accepted")
	}
}

func TestProcessPCM16RejectsInvalidReadCount(t *testing.T) {
	for _, n := range []int{-1, 5} {
		_, err := ProcessPCM16(invalidPCM16Source{n: n}, 4, func([]int16) error { return nil })
		if err == nil {
			t.Errorf("invalid read count %d was accepted", n)
		}
	}
}

func TestProcessPCM16StopsWhenConsumerFails(t *testing.T) {
	wantErr := errors.New("consumer failed")
	source := &testPCM16Source{rate: 12000, samples: []int16{1, 2, 3}}
	count, err := ProcessPCM16(source, 2, func([]int16) error { return wantErr })
	if !errors.Is(err, wantErr) {
		t.Fatalf("error = %v, want wrapped consumer error", err)
	}
	if count != 2 {
		t.Errorf("sample count = %d, want 2 samples delivered to consumer", count)
	}
}

func TestProcessPCM16StopsOnSourceWithoutProgress(t *testing.T) {
	_, err := ProcessPCM16(stalledPCM16Source{}, 8, func([]int16) error { return nil })
	if !errors.Is(err, io.ErrNoProgress) {
		t.Fatalf("error = %v, want io.ErrNoProgress", err)
	}
}
