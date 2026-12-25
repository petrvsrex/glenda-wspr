package wspr

// WSPR Type 3 uses the low 15 bits of Bob Jenkins' lookup3 hashlittle hash,
// with initial value 146. The lookup3 algorithm is public domain.

const wsprCallHashSeed uint32 = 146

func callsignHash15(callsign string) uint16 {
	return uint16(lookup3Hash([]byte(callsign), wsprCallHashSeed) & 0x7fff)
}

func lookup3Hash(key []byte, seed uint32) uint32 {
	length := len(key)
	a := uint32(0xdeadbeef) + uint32(length) + seed
	b, c := a, a
	offset := 0

	// Mix all complete 12-byte blocks except the final block.
	for length-offset > 12 {
		a += uint32(key[offset]) | uint32(key[offset+1])<<8 |
			uint32(key[offset+2])<<16 | uint32(key[offset+3])<<24
		b += uint32(key[offset+4]) | uint32(key[offset+5])<<8 |
			uint32(key[offset+6])<<16 | uint32(key[offset+7])<<24
		c += uint32(key[offset+8]) | uint32(key[offset+9])<<8 |
			uint32(key[offset+10])<<16 | uint32(key[offset+11])<<24
		a, b, c = lookup3Mix(a, b, c)
		offset += 12
	}

	remaining := length - offset
	if remaining == 0 {
		return c
	}

	// Add the final 0..12 bytes as little-endian words.
	for i := 0; i < remaining && i < 4; i++ {
		a += uint32(key[offset+i]) << (8 * uint(i))
	}
	for i := 4; i < remaining && i < 8; i++ {
		b += uint32(key[offset+i]) << (8 * uint(i-4))
	}
	for i := 8; i < remaining; i++ {
		c += uint32(key[offset+i]) << (8 * uint(i-8))
	}

	_, _, c = lookup3Final(a, b, c)
	return c
}

func lookup3Mix(a, b, c uint32) (uint32, uint32, uint32) {
	a -= c
	a ^= rotateLeft32(c, 4)
	c += b
	b -= a
	b ^= rotateLeft32(a, 6)
	a += c
	c -= b
	c ^= rotateLeft32(b, 8)
	b += a
	a -= c
	a ^= rotateLeft32(c, 16)
	c += b
	b -= a
	b ^= rotateLeft32(a, 19)
	a += c
	c -= b
	c ^= rotateLeft32(b, 4)
	b += a
	return a, b, c
}

func lookup3Final(a, b, c uint32) (uint32, uint32, uint32) {
	c ^= b
	c -= rotateLeft32(b, 14)
	a ^= c
	a -= rotateLeft32(c, 11)
	b ^= a
	b -= rotateLeft32(a, 25)
	c ^= b
	c -= rotateLeft32(b, 16)
	a ^= c
	a -= rotateLeft32(c, 4)
	b ^= a
	b -= rotateLeft32(a, 14)
	c ^= b
	c -= rotateLeft32(b, 24)
	return a, b, c
}

func rotateLeft32(x uint32, k uint) uint32 {
	return x<<k | x>>(32-k)
}
