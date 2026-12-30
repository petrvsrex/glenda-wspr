package audio

import (
	"math"
	"testing"
)

func TestLevelScoreTargetAndRange(t *testing.T) {
	cases := []struct {
		name      string
		rmsDBFS   float64
		wantScore int
	}{
		{name: "24 dB below target", rmsDBFS: -48, wantScore: 0},
		{name: "12 dB below target", rmsDBFS: -36, wantScore: 25},
		{name: "at target", rmsDBFS: -24, wantScore: 50},
		{name: "12 dB above target", rmsDBFS: -12, wantScore: 75},
		{name: "24 dB above target", rmsDBFS: 0, wantScore: 100},
		{name: "well below range", rmsDBFS: -80, wantScore: 0},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			rmsFS := math.Pow(10, test.rmsDBFS/20)
			if got := LevelScore(rmsFS, DefaultTargetRMSDBFS); got != test.wantScore {
				t.Fatalf("LevelScore(%g FS) = %d, want %d", rmsFS, got, test.wantScore)
			}
		})
	}
}

func TestLevelScoreUsesConfigurableTarget(t *testing.T) {
	rmsFS := math.Pow(10, -30.0/20)
	if got := LevelScore(rmsFS, -30); got != 50 {
		t.Fatalf("score at custom target = %d, want 50", got)
	}
	if got := LevelScore(rmsFS, -24); got != 38 {
		t.Fatalf("score relative to default target = %d, want 38", got)
	}
}

func TestLevelScoreClampsAtUpperBoundForLowerTarget(t *testing.T) {
	// Full-scale RMS is 48 dB above this -48 dBFS target and must clamp at 100.
	if got := LevelScore(1, -48); got != 100 {
		t.Fatalf("score at upper bound = %d, want 100", got)
	}
}

func TestLevelScoreSilenceAndInvalidValues(t *testing.T) {
	for _, rms := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		if got := LevelScore(rms, DefaultTargetRMSDBFS); got != 0 {
			t.Errorf("LevelScore(%v) = %d, want 0", rms, got)
		}
	}
	for _, target := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), 1} {
		if got := LevelScore(0.1, target); got != 0 {
			t.Errorf("LevelScore(0.1, %v) = %d, want 0", target, got)
		}
	}
}

func TestLevelStatus(t *testing.T) {
	cases := []struct {
		score int
		want  string
	}{
		{0, "below target"},
		{44, "below target"},
		{45, "near target"},
		{50, "near target"},
		{55, "near target"},
		{56, "above target"},
		{100, "above target"},
	}
	for _, test := range cases {
		if got := LevelStatus(test.score); got != test.want {
			t.Errorf("LevelStatus(%d) = %q, want %q", test.score, got, test.want)
		}
	}
}
