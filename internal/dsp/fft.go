package dsp

import (
	"errors"
	"math"
	"math/cmplx"
)

// fftPlan is a reusable radix-2 decimation-in-time FFT plan. It deliberately
// uses only the Go standard library so it also builds on Plan 9/9front.
type fftPlan struct {
	n       int
	reverse []int
	roots   []complex128
}

func newFFTPlan(n int) (*fftPlan, error) {
	if n < 2 || n&(n-1) != 0 {
		return nil, errors.New("FFT size must be a power of two greater than one")
	}
	p := &fftPlan{
		n:       n,
		reverse: make([]int, n),
		roots:   make([]complex128, n/2),
	}
	bits := 0
	for 1<<bits < n {
		bits++
	}
	for i := 0; i < n; i++ {
		v, r := i, 0
		for j := 0; j < bits; j++ {
			r = (r << 1) | (v & 1)
			v >>= 1
		}
		p.reverse[i] = r
	}
	for i := range p.roots {
		angle := -2 * math.Pi * float64(i) / float64(n)
		p.roots[i] = cmplx.Rect(1, angle)
	}
	return p, nil
}

// transform computes an in-place, unnormalised forward FFT.
func (p *fftPlan) transform(data []complex128) {
	for i, j := range p.reverse {
		if i < j {
			data[i], data[j] = data[j], data[i]
		}
	}
	for size := 2; size <= p.n; size <<= 1 {
		half := size / 2
		rootStep := p.n / size
		for base := 0; base < p.n; base += size {
			for j := 0; j < half; j++ {
				u := data[base+j]
				v := p.roots[j*rootStep] * data[base+j+half]
				data[base+j] = u + v
				data[base+j+half] = u - v
			}
		}
	}
}
