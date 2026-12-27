// SPDX-License-Identifier: GPL-3.0-or-later
package wsprd

import (
	"math"
	"testing"
)

func TestWSPR2SNRCorrectionMatchesUpstream(t *testing.T) {
	if WSPR2SNRBandwidthCorrectionDB != 26.3 {
		t.Fatalf("WSPR-2 SNR correction %.1f dB, want upstream value 26.3 dB", WSPR2SNRBandwidthCorrectionDB)
	}
}

func TestFindCandidatesRanksLocalMaximaBySNR(t *testing.T) {
	spectrum := flatTestSpectrum(0.01)
	setTestPeak(&spectrum, 205, 10)
	setTestPeak(&spectrum, 215, 100)
	setTestPeak(&spectrum, 370, 30)

	options := WidebandCandidateOptions()
	options.MaxCandidates = 2
	got, err := FindCandidates(spectrum, options)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d candidates, want 2", len(got))
	}
	if got[0].Bin != 215 || got[1].Bin != 370 {
		t.Fatalf("candidate order is [%d %d], want [215 370]", got[0].Bin, got[1].Bin)
	}
	wantSNR := float64(float32(10*math.Log10(100) - float64(float32(WSPR2SNRBandwidthCorrectionDB))))
	if got[0].SignalToNoiseDB != wantSNR {
		t.Fatalf("SNR %.12f dB, want float32-rounded %.12f dB", got[0].SignalToNoiseDB, wantSNR)
	}
	wantFrequency := float64(float32(float32(215-205) * float32(WSPR2FrequencyBinWidthHz)))
	if got[0].FrequencyOffsetHz != wantFrequency {
		t.Fatalf("frequency offset %.12f Hz, want float32-rounded %.12f Hz", got[0].FrequencyOffsetHz, wantFrequency)
	}
}

func TestFindCandidatesUsesFloat32PeakComparisons(t *testing.T) {
	spectrum := flatTestSpectrum(0.1)
	spectrum.Normalized[204] = 1.0
	// This is a local maximum in float64, but rounds to the same float32
	// value as the left neighbour. Upstream's strict float comparison sees
	// a plateau and must not emit a candidate.
	spectrum.Normalized[205] = 1.0 + 1e-9
	spectrum.Normalized[206] = 0.1

	got, err := FindCandidates(spectrum, WidebandCandidateOptions())
	if err != nil {
		t.Fatal(err)
	}
	for _, candidate := range got {
		if candidate.Bin == 205 {
			t.Fatal("float64-only peak was emitted; upstream float32 should see a plateau")
		}
	}
}

func TestMakeCandidateStoresFloat32Fields(t *testing.T) {
	got := makeCandidate(207, 0.123456789)
	power := float32(0.123456789)
	wantFrequency := float64(float32(float32(207-205) * float32(WSPR2FrequencyBinWidthHz)))
	wantSNR := float64(float32(10*math.Log10(float64(power)) - float64(float32(WSPR2SNRBandwidthCorrectionDB))))
	if got.RelativePower != float64(power) || got.FrequencyOffsetHz != wantFrequency || got.SignalToNoiseDB != wantSNR {
		t.Fatalf("candidate fields do not match upstream float32 storage: got %#v", got)
	}
}

func TestFindCandidatesAppliesFrequencyRangeBeforeOutputLimit(t *testing.T) {
	spectrum := flatTestSpectrum(0.01)
	setTestPeak(&spectrum, 205, 10)  // 0 Hz
	setTestPeak(&spectrum, 215, 20)  // +7.32 Hz
	setTestPeak(&spectrum, 370, 100) // +120.85 Hz

	options := DefaultCandidateOptions()
	options.MaxCandidates = 1
	got, err := FindCandidates(spectrum, options)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Bin != 215 {
		t.Fatalf("got candidates %#v, want only in-band bin 215", got)
	}
}

func TestCandidateOptionsMatchWSPRBandwidths(t *testing.T) {
	spectrum := flatTestSpectrum(0.01)
	setTestPeak(&spectrum, 400, 10) // approximately +142.8 Hz

	regular, err := FindCandidates(spectrum, DefaultCandidateOptions())
	if err != nil {
		t.Fatal(err)
	}
	if len(regular) != 0 {
		t.Fatalf("regular +/-110 Hz search returned out-of-band candidate: %#v", regular)
	}
	wide, err := FindCandidates(spectrum, WidebandCandidateOptions())
	if err != nil {
		t.Fatal(err)
	}
	if len(wide) != 1 || wide[0].Bin != 400 {
		t.Fatalf("wideband search got %#v, want bin 400", wide)
	}
}

func TestFindCandidatesUsesStrictLocalMaxima(t *testing.T) {
	spectrum := flatTestSpectrum(0.01)
	spectrum.Normalized[100] = 2
	spectrum.Normalized[101] = 2 // plateau: neither bin is a strict local maximum
	setTestPeak(&spectrum, 205, 4)

	got, err := FindCandidates(spectrum, WidebandCandidateOptions())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Bin != 205 {
		t.Fatalf("got %#v, want only strict local maximum at bin 205", got)
	}
}

func TestFindCandidatesRespectsUpstreamAcquisitionCapacity(t *testing.T) {
	spectrum := flatTestSpectrum(0.01)
	for bin := 1; bin < 410; bin += 2 {
		spectrum.Normalized[bin] = 2
	}

	got, err := FindCandidates(spectrum, WidebandCandidateOptions())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != WSPR2MaximumAcquisitionCandidates {
		t.Fatalf("got %d candidates, want upstream capacity %d", len(got), WSPR2MaximumAcquisitionCandidates)
	}
	// Acquisition scans from low to high frequency and stops after 200 peaks.
	// All peaks tie, so stable SNR sorting preserves this order.
	if got[0].Bin != 1 || got[len(got)-1].Bin != 399 {
		t.Fatalf("candidate scan bounds are %d..%d, want 1..399", got[0].Bin, got[len(got)-1].Bin)
	}
}

func TestFindCandidatesMoreCandidatesAddsEveryThirdBin(t *testing.T) {
	spectrum := flatTestSpectrum(0.05)
	setTestPeak(&spectrum, 6, 0.2)

	options := WidebandCandidateOptions()
	options.MoreCandidates = true
	got, err := FindCandidates(spectrum, options)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, candidate := range got {
		if candidate.Bin == 6 {
			count++
		}
	}
	if count != 2 {
		t.Fatalf("bin 6 appears %d times, want 2 (local maximum plus -d candidate)", count)
	}
}

func TestFindCandidatesRejectsInvalidInput(t *testing.T) {
	spectrum := flatTestSpectrum(0.01)

	invalid := WidebandCandidateOptions()
	invalid.MaxCandidates = WSPR2MaximumAcquisitionCandidates + 1
	if _, err := FindCandidates(spectrum, invalid); err == nil {
		t.Fatal("expected candidate-limit validation error")
	}

	invalid = WidebandCandidateOptions()
	invalid.MinOffsetHz = 100
	invalid.MaxOffsetHz = -100
	if _, err := FindCandidates(spectrum, invalid); err == nil {
		t.Fatal("expected frequency-range validation error")
	}

	spectrum.Normalized[10] = math.NaN()
	if _, err := FindCandidates(spectrum, WidebandCandidateOptions()); err == nil {
		t.Fatal("expected non-finite spectrum validation error")
	}
}

func flatTestSpectrum(value float64) Spectrum {
	var spectrum Spectrum
	for i := range spectrum.Normalized {
		spectrum.Normalized[i] = value
	}
	return spectrum
}

func setTestPeak(spectrum *Spectrum, bin int, value float64) {
	spectrum.Normalized[bin] = value
}
