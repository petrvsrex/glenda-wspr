// Package wspr implements the WSPR message encoder.
//
// Message-specific code packs information into the common 50-bit WSPR
// payload. EncodeWord then applies the shared FEC, interleaving and
// synchronisation stages. The package uses only the Go standard library so
// it can be built for Plan 9/9front and the usual Unix-like targets without CGO.
package wspr

// EncodeWord converts a packed 50-bit WSPR message into its 162 4-FSK channel
// symbols. It is shared by all WSPR message types; message-specific packing
// belongs in the corresponding message_typeN.go file.
func EncodeWord(word uint64) []byte {
	coded := convolutionalEncode(word)
	interleaved := interleave(coded)
	return addSyncSymbols(interleaved)
}
