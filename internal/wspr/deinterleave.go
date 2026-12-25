package wspr

import "fmt"

// DeinterleaveSoft reverses the WSPR 256-position bit-reversal interleaver.
// Each input value is a log-likelihood ratio for one interleaved encoded bit:
// positive values favour bit 0, negative values favour bit 1.
func DeinterleaveSoft(interleaved []float64) ([]float64, error) {
	if len(interleaved) != SymbolCount {
		return nil, fmt.Errorf("got %d interleaved soft bits, want %d", len(interleaved), SymbolCount)
	}
	out := make([]float64, SymbolCount)
	source := 0
	for i := 0; i < 256; i++ {
		destination := int(reverseByte(byte(i)))
		if destination < SymbolCount {
			out[source] = interleaved[destination]
			source++
		}
	}
	if source != SymbolCount {
		return nil, fmt.Errorf("deinterleaver produced %d bits, want %d", source, SymbolCount)
	}
	return out, nil
}
