package wspr

import "fmt"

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

// SyncBitMatches returns the number of channel symbols whose least
// significant bit matches the WSPR synchronisation sequence. It is useful
// for assessing symbol alignment before message/FEC decoding.
func SyncBitMatches(symbols []byte) (int, error) {
	if len(symbols) != SymbolCount {
		return 0, fmt.Errorf("got %d channel symbols, want %d", len(symbols), SymbolCount)
	}
	matches := 0
	for i, symbol := range symbols {
		if symbol > 3 {
			return 0, fmt.Errorf("channel symbol %d has invalid value %d", i, symbol)
		}
		if symbol&1 == syncVector[i] {
			matches++
		}
	}
	return matches, nil
}

// SyncSequence returns a copy of the 162 WSPR synchronisation bits. The
// sequence is used by receive-side acquisition before FEC decoding.
func SyncSequence() [SymbolCount]byte {
	return syncVector
}
