// SPDX-License-Identifier: GPL-3.0-or-later
package wsprd

import (
	"math"
	"testing"
)

func TestMixedFFTMatchesDirectDFT(t *testing.T) {
	for _, n := range []int{2, 3, 4, 5, 6, 8, 9, 10, 12, 15, 30, 45, 64, 512} {
		t.Run(stringSize(n), func(t *testing.T) {
			input := make([]complex64, n)
			for i := range input {
				input[i] = complex(float32(math.Sin(float64(i)*0.37)), float32(math.Cos(float64(i)*0.19)*0.4))
			}
			plan, err := newMixedFFTPlan(n)
			if err != nil {
				t.Fatal(err)
			}
			got, err := plan.transform(input, false)
			if err != nil {
				t.Fatal(err)
			}
			want := directDFT(input, false)
			for i := range got {
				if difference := absComplex(got[i] - want[i]); difference > 2e-3*float64(n) {
					t.Fatalf("forward FFT[%d] differs: got %v, want %v (delta %.6g)", i, got[i], want[i], difference)
				}
			}
			back, err := plan.transform(got, true)
			if err != nil {
				t.Fatal(err)
			}
			for i := range input {
				wantBack := input[i] * complex(float32(n), 0)
				if difference := absComplex(back[i] - wantBack); difference > 2e-3*float64(n) {
					t.Fatalf("inverse FFT[%d] differs: got %v, want %v (delta %.6g)", i, back[i], wantBack, difference)
				}
			}
		})
	}
}

func TestMixedFFTRejectsUnsupportedLength(t *testing.T) {
	if _, err := newMixedFFTPlan(7); err == nil {
		t.Fatal("expected unsupported FFT factor error")
	}
}

func directDFT(input []complex64, inverse bool) []complex64 {
	n := len(input)
	output := make([]complex64, n)
	sign := -1.0
	if inverse {
		sign = 1
	}
	for k := 0; k < n; k++ {
		var sum complex128
		for j, sample := range input {
			angle := sign * 2 * math.Pi * float64(j*k) / float64(n)
			root := complex(math.Cos(angle), math.Sin(angle))
			sum += complex128(sample) * root
		}
		output[k] = complex(float32(real(sum)), float32(imag(sum)))
	}
	return output
}

func absComplex(value complex64) float64 {
	realPart, imagPart := float64(real(value)), float64(imag(value))
	return math.Hypot(realPart, imagPart)
}

func stringSize(n int) string {
	const digits = "0123456789"
	if n == 0 {
		return "0"
	}
	var buffer [20]byte
	position := len(buffer)
	for n > 0 {
		position--
		buffer[position] = digits[n%10]
		n /= 10
	}
	return string(buffer[position:])
}
