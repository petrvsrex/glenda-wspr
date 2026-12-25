package wspr

// syncVector is the WSPR synchronisation sequence. Each entry is the LSB of
// the corresponding 2-bit channel symbol; the encoded data bit is the MSB.
var syncVector = [SymbolCount]byte{
	1, 1, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 1, 1, 1, 0,
	0, 0, 1, 0, 0, 1, 0, 1, 1, 1, 1, 0, 0, 0, 0, 0,
	0, 0, 1, 0, 0, 1, 0, 1, 0, 0, 0, 0, 0, 0, 1, 0,
	1, 1, 0, 0, 1, 1, 0, 1, 0, 0, 0, 1, 1, 0, 1, 0,
	0, 0, 0, 1, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 0, 1,
	0, 0, 1, 0, 1, 1, 0, 0, 0, 1, 1, 0, 1, 0, 1, 0,
	0, 0, 1, 0, 0, 0, 0, 0, 1, 0, 0, 1, 0, 0, 1, 1,
	1, 0, 1, 1, 0, 0, 1, 1, 0, 1, 0, 0, 0, 1, 1, 1,
	0, 0, 0, 0, 0, 1, 0, 1, 0, 0, 1, 1, 0, 0, 0, 0,
	0, 0, 0, 1, 1, 0, 1, 0, 1, 0, 0, 0, 0, 1, 1, 0,
	0, 0,
}

// addSyncSymbols combines the interleaved data bit (MSB) with the protocol
// synchronisation bit (LSB) to produce the final 162 two-bit channel symbols.
func addSyncSymbols(interleaved []byte) []byte {
	symbols := make([]byte, SymbolCount)
	for i := 0; i < SymbolCount; i++ {
		symbols[i] = syncVector[i] | (interleaved[i] << 1)
	}
	return symbols
}
