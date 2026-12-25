package wspr

// convolutionalEncode applies the WSPR rate-1/2, K=32 convolutional code.
// The 50 message bits are processed MSB first, followed by 31 zero tail bits.
func convolutionalEncode(word uint64) []byte {
	var reg0, reg1 uint32
	coded := make([]byte, 0, SymbolCount)
	for i := 0; i < MessageBits+ConstraintK-1; i++ {
		var bit uint32
		if i < MessageBits {
			bit = uint32((word >> uint(MessageBits-1-i)) & 1)
		}
		reg0 = (reg0 << 1) | bit
		reg1 = (reg1 << 1) | bit
		coded = append(coded,
			parity32(reg0&0xF2D05351),
			parity32(reg1&0xE4613C47),
		)
	}
	return coded
}

func parity32(v uint32) byte {
	var parity byte
	for v != 0 {
		parity ^= byte(v & 1)
		v >>= 1
	}
	return parity
}
