// SPDX-License-Identifier: GPL-3.0-or-later
package wsprd

import (
	"math"
	"testing"
)

func TestRealFFTMatchesDirectDFT(t *testing.T) {
	const scale = float32(1.0 / 32768.0)

	for _, n := range []int{2, 4, 6, 8, 10, 12, 16, 18, 20, 30, 32, 48, 60, 64, 90, 120, 512} {
		t.Run(stringSize(n), func(t *testing.T) {
			samples := make([]int16, n)
			input := make([]complex64, n)
			for i := range samples {
				value := int16((i*73+i*i*11)%60001 - 30000)
				samples[i] = value
				input[i] = complex(float32(value)*scale, 0)
			}

			plan, err := newRealFFTPlan(n)
			if err != nil {
				t.Fatal(err)
			}

			got, err := plan.transformBand(samples, scale, 0, n/2+1)
			if err != nil {
				t.Fatal(err)
			}
			want := directDFT(input, false)

			for k := range got {
				if difference := absComplex(got[k] - want[k]); difference > 2e-3*float64(n) {
					t.Fatalf("real FFT[%d] = %v, want %v (delta %.6g)",
						k, got[k], want[k], difference)
				}
			}

			// Also verify extraction of a non-zero sub-band.
			if n >= 16 {
				first := n / 8
				count := n / 4
				band, err := plan.transformBand(samples, scale, first, count)
				if err != nil {
					t.Fatal(err)
				}
				for i := range band {
					if difference := absComplex(band[i] - want[first+i]); difference > 2e-3*float64(n) {
						t.Fatalf("band bin %d = %v, want %v (delta %.6g)",
							first+i, band[i], want[first+i], difference)
					}
				}
			}
		})
	}
}

func TestRealFFTZeroPadding(t *testing.T) {
	const (
		n     = 64
		scale = float32(1.0 / 32768.0)
	)
	samples := make([]int16, n-7)
	input := make([]complex64, n)
	for i := range samples {
		samples[i] = int16(i*137 - 4000)
		input[i] = complex(float32(samples[i])*scale, 0)
	}

	plan, err := newRealFFTPlan(n)
	if err != nil {
		t.Fatal(err)
	}
	got, err := plan.transformBand(samples, scale, 0, n/2+1)
	if err != nil {
		t.Fatal(err)
	}
	want := directDFT(input, false)
	for k := range got {
		if difference := absComplex(got[k] - want[k]); difference > 2e-3*float64(n) {
			t.Fatalf("zero-padded real FFT[%d] differs: got %v, want %v",
				k, got[k], want[k])
		}
	}
}

func TestRealFFTRejectsInvalidInput(t *testing.T) {
	for _, n := range []int{0, 1, 3, 14} {
		if _, err := newRealFFTPlan(n); err == nil {
			t.Errorf("newRealFFTPlan(%d) unexpectedly succeeded", n)
		}
	}

	plan, err := newRealFFTPlan(16)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plan.transformBand(make([]int16, 17), 1, 0, 1); err == nil {
		t.Error("expected oversized input error")
	}
	if _, err := plan.transformBand(make([]int16, 16), 1, -1, 1); err == nil {
		t.Error("expected negative first-bin error")
	}
	if _, err := plan.transformBand(make([]int16, 16), 1, 0, 10); err == nil {
		t.Error("expected out-of-range bin error")
	}
	if _, err := plan.transformBand(make([]int16, 16), float32(math.NaN()), 0, 1); err == nil {
		t.Error("expected non-finite scale error")
	}
}

func BenchmarkRealFFTChannelBand(b *testing.B) {
	const (
		n     = WSPR2BasebandSamples * 32
		count = WSPR2BasebandSamples
		scale = float32(1.0 / 32768.0)
	)
	centerBin := int(math.Round(WSPR2AudioCenterHz * float64(n) / float64(WSPR2AudioSampleRate)))

	plan, err := newRealFFTPlan(n)
	if err != nil {
		b.Fatal(err)
	}
	samples := make([]int16, n)

	b.ReportAllocs()
	b.SetBytes(int64(n * 2))
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		if _, err := plan.transformChannel(samples, scale, centerBin, count); err != nil {
			b.Fatal(err)
		}
	}
}

func TestRealFFTChannelOrderMatchesDirectDFT(t *testing.T) {
	const scale = float32(1.0 / 32768.0)

	cases := []struct {
		n         int
		channel   int
		centerBin int
	}{
		{32, 8, 10},
		{64, 16, 20},
		{120, 12, 30},
	}

	for _, tc := range cases {
		t.Run(stringSize(tc.n), func(t *testing.T) {
			samples := make([]int16, tc.n)
			input := make([]complex64, tc.n)
			for i := range samples {
				samples[i] = int16((i*73+i*i*11)%60001 - 30000)
				input[i] = complex(float32(samples[i])*scale, 0)
			}

			plan, err := newRealFFTPlan(tc.n)
			if err != nil {
				t.Fatal(err)
			}
			got, err := plan.transformChannel(samples, scale, tc.centerBin, tc.channel)
			if err != nil {
				t.Fatal(err)
			}
			want := directDFT(input, false)

			halfBand := tc.channel / 2
			for i := range got {
				bin := tc.centerBin + i
				if i > halfBand {
					bin -= tc.channel
				}
				if difference := absComplex(got[i] - want[bin]); difference > 2e-3*float64(tc.n) {
					t.Fatalf("channel[%d] (FFT bin %d) = %v, want %v (delta %.6g)",
						i, bin, got[i], want[bin], difference)
				}
			}
		})
	}
}
