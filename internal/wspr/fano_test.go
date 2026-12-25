package wspr

import (
	"math"
	"math/rand"
	"testing"
)

func TestDeinterleaveSoftRoundTrip(t *testing.T) {
	coded := make([]float64, SymbolCount)
	for i := range coded {
		coded[i] = float64(i) - 80.5
	}

	interleaved := make([]float64, SymbolCount)
	source := 0
	for i := 0; i < 256; i++ {
		destination := int(reverseByte(byte(i)))
		if destination < SymbolCount {
			interleaved[destination] = coded[source]
			source++
		}
	}

	got, err := DeinterleaveSoft(interleaved)
	if err != nil {
		t.Fatal(err)
	}
	for i := range coded {
		if got[i] != coded[i] {
			t.Fatalf("deinterleaved LLR %d = %v, want %v", i, got[i], coded[i])
		}
	}
}

func TestFanoDecodeSoftAllMessageTypes(t *testing.T) {
	cases := []struct {
		name string
		word uint64
	}{
		{"type1", mustPackType1(t, "PD2K", "JO21", 10)},
		{"type2-prefix", mustPackType2(t, "PJ4/K1ABC", 37)},
		{"type2-suffix", mustPackType2(t, "K1ABC/P", 37)},
		{"type3", mustPackType3(t, "PJ4/K1ABC", "FK52UD", 37)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			symbols := EncodeWord(tc.word)
			llr := channelSymbolsToIdealLLR(symbols, 8)
			deinterleaved, err := DeinterleaveSoft(llr)
			if err != nil {
				t.Fatal(err)
			}
			got, _, err := FanoDecodeSoft(deinterleaved, 0)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.word {
				t.Fatalf("decoded word = 0x%013x, want 0x%013x", got, tc.word)
			}
		})
	}
}

func TestFanoDecodeSoftCorrectsLowConfidenceBitErrors(t *testing.T) {
	word, err := PackType1("K1ABC", "FN42", 37)
	if err != nil {
		t.Fatal(err)
	}
	symbols := EncodeWord(word)
	llr := channelSymbolsToIdealLLR(symbols, 5)

	// Corrupt a few low-confidence encoded bits. The decoder should use the
	// remaining redundancy and the known zero tail to recover the payload.
	for _, index := range []int{7, 29, 68, 109, 151} {
		llr[index] = -0.15
	}
	deinterleaved, err := DeinterleaveSoft(llr)
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := FanoDecodeSoft(deinterleaved, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got != word {
		t.Fatalf("decoded word = 0x%013x, want 0x%013x", got, word)
	}
}

func TestFanoDecodeSoftRejectsInvalidInput(t *testing.T) {
	if _, _, err := FanoDecodeSoft(make([]float64, SymbolCount-1), 0); err == nil {
		t.Fatal("expected length error")
	}
	bad := make([]float64, SymbolCount)
	bad[4] = math.NaN()
	if _, _, err := FanoDecodeSoft(bad, 0); err == nil {
		t.Fatal("expected non-finite LLR error")
	}
}

func TestFanoDecodeSoftRandomizedRoundTrips(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	for i := 0; i < 25; i++ {
		word := rng.Uint64() & ((uint64(1) << MessageBits) - 1)
		symbols := EncodeWord(word)
		llr := channelSymbolsToIdealLLR(symbols, 6)
		deinterleaved, err := DeinterleaveSoft(llr)
		if err != nil {
			t.Fatal(err)
		}
		got, _, err := FanoDecodeSoft(deinterleaved, 0)
		if err != nil {
			t.Fatalf("iteration %d: %v", i, err)
		}
		if got != word {
			t.Fatalf("iteration %d: decoded 0x%x, want 0x%x", i, got, word)
		}
	}
}

func channelSymbolsToIdealLLR(symbols []byte, strength float64) []float64 {
	llr := make([]float64, len(symbols))
	for i, symbol := range symbols {
		if symbol&2 == 0 {
			llr[i] = strength
		} else {
			llr[i] = -strength
		}
	}
	return llr
}

func mustPackType1(t *testing.T, call, grid string, power int) uint64 {
	t.Helper()
	word, err := PackType1(call, grid, power)
	if err != nil {
		t.Fatal(err)
	}
	return word
}

func mustPackType2(t *testing.T, call string, power int) uint64 {
	t.Helper()
	word, err := PackType2(call, power)
	if err != nil {
		t.Fatal(err)
	}
	return word
}

func mustPackType3(t *testing.T, call, grid string, power int) uint64 {
	t.Helper()
	word, err := PackType3(call, grid, power)
	if err != nil {
		t.Fatal(err)
	}
	return word
}

func TestFanoMetricPerInputBit(t *testing.T) {
	const metric = 810
	want := 10.0
	if got := FanoMetricPerInputBit(metric); got != want {
		t.Fatalf("FanoMetricPerInputBit(%d) = %.4f, want %.4f", metric, got, want)
	}
}
