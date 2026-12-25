package wspr

// interleave applies the WSPR 256-position bit-reversal interleaver to the
// 162 convolutionally encoded bits.
func interleave(in []byte) []byte {
	out := make([]byte, SymbolCount)
	source := 0
	for i := 0; i < 256; i++ {
		destination := int(reverseByte(byte(i)))
		if destination < SymbolCount {
			out[destination] = in[source]
			source++
		}
	}
	return out
}

func reverseByte(v byte) byte {
	var out byte
	for i := 0; i < 8; i++ {
		out = (out << 1) | (v & 1)
		v >>= 1
	}
	return out
}
