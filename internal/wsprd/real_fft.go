// SPDX-License-Identifier: GPL-3.0-or-later
package wsprd

import (
	"errors"
	"fmt"
	"math"
)

// realFFTPlan computes selected non-negative frequency bins of a real,
// even-length input using one complex FFT of half the length.
//
// transformChannel preserves the frequency-bin ordering used by wsprd's
// FFT-bin channelizer.
type realFFTPlan struct {
	n    int
	half *mixedFFTPlan
}

func newRealFFTPlan(n int) (*realFFTPlan, error) {
	if n < 2 || n&1 != 0 {
		return nil, errors.New("real FFT length must be positive and even")
	}
	half, err := newMixedFFTPlan(n / 2)
	if err != nil {
		return nil, fmt.Errorf("create half-length FFT plan: %w", err)
	}
	return &realFFTPlan{n: n, half: half}, nil
}

// transformBand returns count consecutive non-negative frequency bins
// beginning at firstBin. The transform is unnormalised.
func (p *realFFTPlan) transformBand(
	input []int16,
	scale float32,
	firstBin int,
	count int,
) ([]complex64, error) {
	return p.transformSelected(input, scale, firstBin, count, false)
}

// transformChannel returns outputSize consecutive channel bins in the same
// wrapped order used by wsprd: centerBin through centerBin+outputSize/2,
// followed by centerBin-outputSize/2+1 through centerBin-1.
func (p *realFFTPlan) transformChannel(
	input []int16,
	scale float32,
	centerBin int,
	outputSize int,
) ([]complex64, error) {
	if outputSize < 2 || outputSize&1 != 0 {
		return nil, errors.New("real FFT channel size must be positive and even")
	}
	return p.transformSelected(input, scale, centerBin, outputSize, true)
}

func (p *realFFTPlan) transformSelected(
	input []int16,
	scale float32,
	firstBin int,
	count int,
	channelOrder bool,
) ([]complex64, error) {
	if p == nil || p.half == nil {
		return nil, errors.New("nil real FFT plan")
	}
	if len(input) > p.n {
		return nil, fmt.Errorf("real FFT input has %d samples; plan requires at most %d", len(input), p.n)
	}
	if math.IsNaN(float64(scale)) || math.IsInf(float64(scale), 0) {
		return nil, errors.New("real FFT input scale must be finite")
	}

	maxBins := p.n/2 + 1
	if channelOrder {
		halfBand := count / 2
		if firstBin-halfBand < 0 || firstBin+halfBand >= p.n/2 {
			return nil, errors.New("requested channel does not fit inside the positive FFT spectrum")
		}
	} else if count < 0 || firstBin < 0 || firstBin > maxBins || count > maxBins-firstBin {
		return nil, errors.New("real FFT frequency-bin range is out of bounds")
	}

	result := make([]complex64, count)
	if count == 0 {
		return result, nil
	}

	m := p.n / 2
	packed := make([]complex64, m)
	transformed := make([]complex64, m)
	work := make([]complex64, m)

	// Pack x[2*i] + j*x[2*i+1] into a half-length complex sequence.
	for i := 0; i < m; i++ {
		even, odd := float32(0), float32(0)
		evenIndex := 2 * i
		oddIndex := evenIndex + 1
		if evenIndex < len(input) {
			even = float32(input[evenIndex]) * scale
		}
		if oddIndex < len(input) {
			odd = float32(input[oddIndex]) * scale
		}
		packed[i] = complex(even, odd)
	}

	p.half.transformInto(transformed, work, packed, 0, 1, false)

	// Reconstruct X[k] from Z[k] and conjugate(Z[-k]):
	// X[k] = 0.5 * (Z[k] + conj(Z[-k])
	//               - j*W[k]*(Z[k] - conj(Z[-k]))).
	halfBand := count / 2
	for i := range result {
		k := firstBin + i
		if channelOrder && i > halfBand {
			k -= count
		}

		base := k % m
		mirror := (m - base) % m
		z := transformed[base]
		mirrored := transformed[mirror]
		conjugateMirror := complex(real(mirrored), -imag(mirrored))

		angle := -math.Pi * float64(k) / float64(m)
		sine, cosine := math.Sincos(angle)
		twiddle := complex(float32(cosine), float32(sine))

		difference := z - conjugateMirror
		correction := complex(float32(0), float32(-1)) * twiddle * difference
		result[i] = (z + conjugateMirror + correction) * 0.5
	}

	return result, nil
}
