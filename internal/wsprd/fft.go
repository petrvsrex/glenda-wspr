// SPDX-License-Identifier: GPL-3.0-or-later
package wsprd

import (
	"errors"
	"fmt"
	"math"
)

// mixedFFTPlan is a small-radix Cooley-Tukey FFT plan. It supports transform
// lengths whose prime factors are 2, 3 and 5, which covers the transform sizes
// used by wsprd's WSPR-2 WAV preprocessing path.
//
// Both directions are unnormalised, matching FFTW's default transform scaling.
type mixedFFTPlan struct {
	n      int
	radix  int
	m      int
	sub    *mixedFFTPlan
	steps  []complex64
	roots  []complex64
	bitRev []int
	fft    []complex64
}

func newMixedFFTPlan(n int) (*mixedFFTPlan, error) {
	if n < 1 {
		return nil, errors.New("FFT length must be positive")
	}
	p := &mixedFFTPlan{n: n}
	if n == 1 {
		return p, nil
	}

	// Small powers of two are faster as a single in-place radix-2 transform.
	if n <= 64 && n&(n-1) == 0 {
		p.radix = 2
		p.bitRev = make([]int, n)
		p.fft = make([]complex64, n/2)
		bits := 0
		for 1<<bits < n {
			bits++
		}
		for i := 0; i < n; i++ {
			v, reversed := i, 0
			for j := 0; j < bits; j++ {
				reversed = (reversed << 1) | (v & 1)
				v >>= 1
			}
			p.bitRev[i] = reversed
		}
		for i := range p.fft {
			angle := -2 * math.Pi * float64(i) / float64(n)
			p.fft[i] = complex(float32(math.Cos(angle)), float32(math.Sin(angle)))
		}
		return p, nil
	}

	radix := 0
	for _, candidate := range []int{2, 3, 5} {
		if n%candidate == 0 {
			radix = candidate
			break
		}
	}
	if radix == 0 {
		return nil, fmt.Errorf("FFT length %d contains a factor other than 2, 3 or 5", n)
	}
	p.radix = radix
	p.m = n / radix
	var err error
	p.sub, err = newMixedFFTPlan(p.m)
	if err != nil {
		return nil, err
	}

	p.steps = make([]complex64, radix)
	p.roots = make([]complex64, radix*radix)
	for q := 0; q < radix; q++ {
		angle := -2 * math.Pi * float64(q) / float64(n)
		p.steps[q] = complex(float32(math.Cos(angle)), float32(math.Sin(angle)))
		for l := 0; l < radix; l++ {
			rootAngle := -2 * math.Pi * float64(q*l) / float64(radix)
			p.roots[q*radix+l] = complex(float32(math.Cos(rootAngle)), float32(math.Sin(rootAngle)))
		}
	}
	return p, nil
}

// transform returns a new transformed slice. The input is not modified.
// Inverse transforms are deliberately not divided by n.
func (p *mixedFFTPlan) transform(input []complex64, inverse bool) ([]complex64, error) {
	if p == nil {
		return nil, errors.New("nil FFT plan")
	}
	if len(input) != p.n {
		return nil, fmt.Errorf("FFT input has %d values; plan requires %d", len(input), p.n)
	}
	output := make([]complex64, p.n)
	work := make([]complex64, p.n)
	p.transformInto(output, work, input, 0, 1, inverse)
	return output, nil
}

func (p *mixedFFTPlan) transformInto(dst, work, src []complex64, offset, stride int, inverse bool) {
	if p.n == 1 {
		dst[0] = src[offset]
		return
	}

	if p.bitRev != nil {
		for i := 0; i < p.n; i++ {
			dst[i] = src[offset+i*stride]
		}
		for i, j := range p.bitRev {
			if i < j {
				dst[i], dst[j] = dst[j], dst[i]
			}
		}
		for size := 2; size <= p.n; size <<= 1 {
			half := size / 2
			rootStep := p.n / size
			for base := 0; base < p.n; base += size {
				for j := 0; j < half; j++ {
					root := p.fft[j*rootStep]
					if inverse {
						root = complex(real(root), -imag(root))
					}
					u := dst[base+j]
					v := root * dst[base+j+half]
					dst[base+j] = u + v
					dst[base+j+half] = u - v
				}
			}
		}
		return
	}

	// Decimate in time into radix interleaved subsequences. Each child writes
	// into its own disjoint dst/work slice, so the complete transform needs
	// only two O(n) work buffers and does not allocate recursively.
	for q := 0; q < p.radix; q++ {
		lo := q * p.m
		hi := lo + p.m
		p.sub.transformInto(dst[lo:hi], work[lo:hi], src, offset+q*stride, stride*p.radix, inverse)
	}

	var mixed [5]complex64
	var twiddle [5]complex64
	var step [5]complex64
	for q := 0; q < p.radix; q++ {
		twiddle[q] = 1
		step[q] = p.steps[q]
		if inverse {
			step[q] = complex(real(step[q]), -imag(step[q]))
		}
	}
	for k := 0; k < p.m; k++ {
		for q := 0; q < p.radix; q++ {
			// Reset the recurrence periodically. Without this, float32 phase
			// error can accumulate over very long production transforms.
			if k&255 == 0 && q != 0 {
				angle := -2 * math.Pi * float64(q*k) / float64(p.n)
				if inverse {
					angle = -angle
				}
				twiddle[q] = complex(float32(math.Cos(angle)), float32(math.Sin(angle)))
			}
			mixed[q] = dst[q*p.m+k] * twiddle[q]
			twiddle[q] *= step[q]
		}
		for l := 0; l < p.radix; l++ {
			var sum complex64
			for q := 0; q < p.radix; q++ {
				root := p.roots[q*p.radix+l]
				if inverse {
					root = complex(real(root), -imag(root))
				}
				sum += mixed[q] * root
			}
			work[k+l*p.m] = sum
		}
	}
	copy(dst, work[:p.n])
}
