package audio

import (
	"math"
	"reflect"
	"testing"
)

func TestMeterSnapshotSilence(t *testing.T) {
	var meter Meter
	meter.Process(make([]int16, 32))

	got := meter.Snapshot()
	if got.SampleCount != 32 {
		t.Fatalf("sample count = %d, want 32", got.SampleCount)
	}
	if got.Peak != 0 || got.RMS != 0 || got.DCOffset != 0 || got.ClipRatio != 0 {
		t.Fatalf("silence metrics = %+v, want zero levels", got)
	}
}

func TestMeterSnapshotKnownSamples(t *testing.T) {
	samples := []int16{32767, -32768, 0}
	var meter Meter
	meter.Process(samples)

	got := meter.Snapshot()
	wantRMS := math.Sqrt((32767.0*32767.0 + 32768.0*32768.0) / 3) / pcm16FullScale
	wantDC := (-1.0 / 3) / pcm16FullScale

	if got.SampleCount != uint64(len(samples)) {
		t.Errorf("sample count = %d, want %d", got.SampleCount, len(samples))
	}
	if got.Peak != 1 {
		t.Errorf("peak = %.12f, want 1", got.Peak)
	}
	if math.Abs(got.RMS-wantRMS) > 1e-12 {
		t.Errorf("RMS = %.12f, want %.12f", got.RMS, wantRMS)
	}
	if math.Abs(got.DCOffset-wantDC) > 1e-12 {
		t.Errorf("DC offset = %.12f, want %.12f", got.DCOffset, wantDC)
	}
	if math.Abs(got.ClipRatio-(2.0/3.0)) > 1e-12 {
		t.Errorf("clip ratio = %.12f, want %.12f", got.ClipRatio, 2.0/3.0)
	}
}

func TestMeterProcessIsIndependentOfBlockBoundaries(t *testing.T) {
	samples := []int16{0, 100, -100, 32767, 1234, -32768, -1, 42, -42, 0}

	var whole, chunked Meter
	whole.Process(samples)
	chunked.Process(samples[:1])
	chunked.Process(samples[1:4])
	chunked.Process(samples[4:8])
	chunked.Process(samples[8:])

	if got, want := chunked.Snapshot(), whole.Snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("chunked metrics = %+v, whole-buffer metrics = %+v", got, want)
	}
}

func TestMeterClipRatioCountsOnlyExactPCM16Endpoints(t *testing.T) {
	var meter Meter
	meter.Process([]int16{32766, -32767, 32767, -32768})

	got := meter.Snapshot()
	if got.ClipRatio != 0.5 {
		t.Errorf("clip ratio = %.12f, want 0.5", got.ClipRatio)
	}
}

func TestMeterReset(t *testing.T) {
	var meter Meter
	meter.Process([]int16{1000, -1000})
	meter.Reset()

	if got := meter.Snapshot(); got != (Metrics{}) {
		t.Fatalf("metrics after Reset = %+v, want zero value", got)
	}

	meter.Process([]int16{16384, -16384})
	if got := meter.Snapshot(); got.SampleCount != 2 || got.Peak != 0.5 {
		t.Fatalf("metrics after reuse = %+v, want two samples at 0.5 FS peak", got)
	}
}

func TestMeterEmptySnapshot(t *testing.T) {
	var meter Meter
	meter.Process(nil)
	if got := meter.Snapshot(); got != (Metrics{}) {
		t.Fatalf("empty snapshot = %+v, want zero value", got)
	}
}
