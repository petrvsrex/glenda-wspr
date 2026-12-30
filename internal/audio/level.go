package audio

import "math"

const (
	// DefaultTargetRMSDBFS is a provisional reference level for receive audio.
	// It is configurable by the inspect command and is not a universal optimum.
	DefaultTargetRMSDBFS = -24.0

	// LevelRangeDB maps 24 dB below the target to 0 and 24 dB above it to 100.
	LevelRangeDB = 24.0
)

// LevelScore maps an RMS amplitude in full-scale units to a simple 0..100
// input-level indicator. The target maps to 50; each 24 dB below or above the
// target maps to 0 or 100 respectively. Values are clamped to that range.
//
// The score describes audio level only. It does not measure SNR, distortion,
// or the likelihood that a WSPR signal can be decoded.
func LevelScore(rmsFS, targetRMSDBFS float64) int {
	if math.IsNaN(rmsFS) || math.IsInf(rmsFS, 0) || rmsFS <= 0 ||
		math.IsNaN(targetRMSDBFS) || math.IsInf(targetRMSDBFS, 0) || targetRMSDBFS > 0 {
		return 0
	}

	rmsDBFS := 20 * math.Log10(rmsFS)
	score := 50 + (rmsDBFS-targetRMSDBFS)*(50/LevelRangeDB)
	if score <= 0 {
		return 0
	}
	if score >= 100 {
		return 100
	}
	return int(math.Round(score))
}

// LevelStatus describes the score relative to the configured target.
// Scores from 45 through 55 are considered near the target.
func LevelStatus(score int) string {
	switch {
	case score < 45:
		return "below target"
	case score > 55:
		return "above target"
	default:
		return "near target"
	}
}
