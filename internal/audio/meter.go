// Package audio contains platform-independent audio sample analysis.
package audio

import "math"

const pcm16FullScale = 32768.0

// Metrics describes the level of a sequence of signed PCM16 samples.
//
// Peak, RMS and DCOffset are normalized to the negative PCM16 full-scale
// magnitude (32768), so their units are full-scale amplitude (FS). ClipRatio
// is the fraction of samples equal to either signed PCM16 endpoint. It detects
// digital full-scale hits; it is not a measurement of analogue distortion.
type Metrics struct {
	SampleCount uint64  `json:"sample_count"`
	Peak        float64 `json:"peak_fs"`
	RMS         float64 `json:"rms_fs"`
	DCOffset    float64 `json:"dc_offset_fs"`
	ClipRatio   float64 `json:"clip_ratio"`
}

// Meter incrementally measures PCM16 audio. A Meter is intended to be owned
// by one goroutine; callers should serialize Process, Snapshot and Reset.
type Meter struct {
	sampleCount    uint64
	peak           uint32
	sum            float64
	sumSquares     float64
	fullScaleCount uint64
}

// Process adds samples to the current measurement window. Calls may use any
// block size; processing the same samples in the same order produces identical
// metrics regardless of block boundaries.
func (m *Meter) Process(samples []int16) {
	for _, sample := range samples {
		value := int32(sample)
		magnitude := value
		if magnitude < 0 {
			magnitude = -magnitude
		}
		if uint32(magnitude) > m.peak {
			m.peak = uint32(magnitude)
		}

		sampleValue := float64(sample)
		m.sum += sampleValue
		m.sumSquares += sampleValue * sampleValue
		if sample == -32768 || sample == 32767 {
			m.fullScaleCount++
		}
		m.sampleCount++
	}
}

// Snapshot returns metrics for all samples processed since the last Reset.
// An empty measurement window returns zero-valued metrics.
func (m *Meter) Snapshot() Metrics {
	if m.sampleCount == 0 {
		return Metrics{}
	}

	count := float64(m.sampleCount)
	return Metrics{
		SampleCount: m.sampleCount,
		Peak:        float64(m.peak) / pcm16FullScale,
		RMS:         math.Sqrt(m.sumSquares/count) / pcm16FullScale,
		DCOffset:    (m.sum / count) / pcm16FullScale,
		ClipRatio:   float64(m.fullScaleCount) / count,
	}
}

// Reset clears all accumulated measurements.
func (m *Meter) Reset() {
	*m = Meter{}
}
