// SPDX-License-Identifier: GPL-3.0-or-later
package wsprd

import (
	"errors"
	"math"
	"math/rand"
	"testing"

	"github.com/petrvsrex/glenda-wspr/internal/wspr"
)

func TestWSPRDFanoMetricTableMatchesUpstreamCalibration(t *testing.T) {
	table := buildFanoMetricTable(0.45)
	checks := []struct {
		index int
		want0 int
		want1 int
	}{
		{0, 5, -137},
		{127, -5, -5},
		{128, -5, -5},
		{255, -137, 5},
	}
	for _, check := range checks {
		if table[0][check.index] != check.want0 {
			t.Errorf("mettab[0][%d] = %d, want %d", check.index, table[0][check.index], check.want0)
		}
		if table[1][check.index] != check.want1 {
			t.Errorf("mettab[1][%d] = %d, want %d", check.index, table[1][check.index], check.want1)
		}
	}
}

func TestWSPRDFanoDecodeAllMessageTypes(t *testing.T) {
	cases := []struct {
		name string
		word uint64
	}{
		{"type1", wsprdMustPackType1(t, "PD2K", "JO21", 10)},
		{"type2-prefix", wsprdMustPackType2(t, "PJ4/K1ABC", 37)},
		{"type2-suffix", wsprdMustPackType2(t, "K1ABC/P", 37)},
		{"type3", wsprdMustPackType3(t, "PJ4/K1ABC", "FK52UD", 37)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			encoded := wspr.EncodeWord(tc.word)
			soft := softBytesForChannelSymbols(encoded, 24, 232)
			got, err := DecodeSoftSymbols(soft, FanoOptions{})
			if err != nil {
				t.Fatalf("Fano decode failed: %v", err)
			}
			if got.PayloadWord != tc.word {
				t.Errorf("payload = %#013x, want %#013x", got.PayloadWord, tc.word)
			}
			if got.Metric <= 0 {
				t.Errorf("path metric = %d, want positive metric for this high-confidence vector", got.Metric)
			}
			if got.MaxProgress != wsprdFanoInputBits-1 {
				t.Errorf("max progress = %d, want %d", got.MaxProgress, wsprdFanoInputBits-1)
			}
		})
	}
}

func TestWSPRDFanoStopsAtInvalidPayloadAfterSuccessfulFEC(t *testing.T) {
	// The zero payload is a valid convolutional codeword but not a valid WSPR
	// Type 1/2/3 message. wsprd exits the timing search after Fano succeeds and
	// applies message sanity checks afterwards.
	soft := softBytesForChannelSymbols(wspr.EncodeWord(0), 24, 232)
	got, err := DecodeSoftSymbols(soft, FanoOptions{})
	if !errors.Is(err, ErrInvalidWSPRPayload) {
		t.Fatalf("decode error = %v, want ErrInvalidWSPRPayload", err)
	}
	if got.PayloadWord != 0 || got.Cycles == 0 || got.MaxProgress != wsprdFanoInputBits-1 {
		t.Fatalf("Fano success diagnostics were not retained: %+v", got)
	}
}

func TestWSPRDFanoDecodeCorrectsLowConfidenceErrors(t *testing.T) {
	word, err := wspr.PackType1("K1ABC", "FN42", 37)
	if err != nil {
		t.Fatal(err)
	}
	encoded := wspr.EncodeWord(word)
	soft := softBytesForChannelSymbols(encoded, 48, 208)

	// Damage several transmitted data-bit metrics without changing the sync
	// bit. The sequential decoder should recover the payload from redundancy.
	for _, index := range []int{7, 29, 68, 109, 151} {
		if soft[index] < 128 {
			soft[index] = 132
		} else {
			soft[index] = 124
		}
	}
	got, err := DecodeSoftSymbols(soft, FanoOptions{})
	if err != nil {
		t.Fatalf("Fano decode failed: %v", err)
	}
	if got.PayloadWord != word {
		t.Fatalf("payload = %#013x, want %#013x", got.PayloadWord, word)
	}
}

func TestWSPRDFanoDecoderMatchesDemodulatedSymbols(t *testing.T) {
	cases := []struct {
		name string
		call string
		grid string
		pwr  int
	}{
		{"type1", "K1ABC", "FN42", 37},
		{"type2", "PJ4/K1ABC", "", 37},
		{"type3", "PJ4/K1ABC", "FK52UD", 37},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var word uint64
			var channelSymbols []byte
			var err error
			switch tc.name {
			case "type1":
				word, err = wspr.PackType1(tc.call, tc.grid, tc.pwr)
			case "type2":
				word, err = wspr.PackType2(tc.call, tc.pwr)
			case "type3":
				word, err = wspr.PackType3(tc.call, tc.grid, tc.pwr)
			}
			if err != nil {
				t.Fatal(err)
			}
			channelSymbols = wspr.EncodeWord(word)
			baseband := makeSyntheticBaseband(channelSymbols, 46080, 768, -3.25, 1.0, 0.1)
			fine := FineSync{
				StartSample:       768,
				FrequencyOffsetHz: -3.25,
				DriftHz:           1.0,
				Sync:              1,
			}
			for _, blockSize := range []int{1, 2, 3, 6, 9} {
				demod, err := NoncoherentSequenceDetection(baseband, fine, NoncoherentOptions{BlockSize: blockSize, SymbolFactor: 50})
				if err != nil {
					t.Fatal(err)
				}
				got, err := DecodeDemodulated(demod, FanoOptions{})
				if err != nil {
					t.Fatalf("block size %d: decode demodulated symbols: %v (RMS %.2f)", blockSize, err, demod.RMS)
				}
				if got.PayloadWord != word {
					t.Fatalf("block size %d: payload = %#013x, want %#013x", blockSize, got.PayloadWord, word)
				}
			}
		})
	}
}

func TestWSPRDFanoDeinterleaveMatchesFloatPermutation(t *testing.T) {
	input := make([]uint8, wsprdSymbolCount)
	floatInput := make([]float64, wsprdSymbolCount)
	for i := range input {
		input[i] = uint8(i)
		floatInput[i] = float64(i)
	}
	got := deinterleaveBytes(input)
	want, err := wspr.DeinterleaveSoft(floatInput)
	if err != nil {
		t.Fatal(err)
	}
	for i := range got {
		if float64(got[i]) != want[i] {
			t.Fatalf("deinterleaved[%d] = %d, want %.0f", i, got[i], want[i])
		}
	}
}

func TestWSPRDFanoRMSGateAndOptions(t *testing.T) {
	below := DemodulatedSymbols{RMS: wsprdFanoDefaultMinRMS}
	_, err := DecodeDemodulated(below, FanoOptions{})
	if !errors.Is(err, ErrFanoRMSBelowLimit) {
		t.Fatalf("RMS threshold error = %v, want ErrFanoRMSBelowLimit", err)
	}

	above := DemodulatedSymbols{RMS: wsprdFanoDefaultMinRMS + 1}
	_, err = DecodeDemodulated(above, FanoOptions{})
	if err == nil || errors.Is(err, ErrFanoRMSBelowLimit) {
		t.Fatalf("zero soft-symbol input should fail during Fano decode, got %v", err)
	}

	bad := FanoOptions{MetricBias: math.NaN()}
	if _, err := DecodeSoftSymbols(make([]uint8, wsprdSymbolCount), bad); err == nil {
		t.Fatal("expected non-finite metric bias error")
	}
	if _, err := DecodeSoftSymbols(make([]uint8, wsprdSymbolCount-1), FanoOptions{}); err == nil {
		t.Fatal("expected soft-symbol length error")
	}
}

func softBytesForChannelSymbols(symbols []byte, zeroValue, oneValue uint8) []uint8 {
	out := make([]uint8, len(symbols))
	for i, symbol := range symbols {
		if (symbol>>1)&1 != 0 {
			out[i] = oneValue
		} else {
			out[i] = zeroValue
		}
	}
	return out
}

func wsprdMustPackType1(t *testing.T, call, grid string, power int) uint64 {
	t.Helper()
	word, err := wspr.PackType1(call, grid, power)
	if err != nil {
		t.Fatal(err)
	}
	return word
}

func wsprdMustPackType2(t *testing.T, call string, power int) uint64 {
	t.Helper()
	word, err := wspr.PackType2(call, power)
	if err != nil {
		t.Fatal(err)
	}
	return word
}

func wsprdMustPackType3(t *testing.T, call, grid string, power int) uint64 {
	t.Helper()
	word, err := wspr.PackType3(call, grid, power)
	if err != nil {
		t.Fatal(err)
	}
	return word
}

func TestWSPRDFanoTimeoutReportsProgress(t *testing.T) {
	// A fixed noise-like vector forces backtracking beyond a one-cycle-per-bit
	// budget while keeping the timeout test deterministic.
	random := rand.New(rand.NewSource(0))
	soft := make([]uint8, wsprdSymbolCount)
	for i := range soft {
		soft[i] = uint8(random.Intn(256))
	}
	options := DefaultFanoOptions()
	options.MaxCyclesPerBit = 1
	got, err := DecodeSoftSymbols(soft, options)
	if !errors.Is(err, ErrFanoTimeout) {
		t.Fatalf("decode error = %v, want ErrFanoTimeout", err)
	}
	if got.Cycles == 0 {
		t.Fatal("timeout result did not report decoder cycles")
	}
	if got.MaxProgress < 0 || got.MaxProgress >= wsprdFanoInputBits {
		t.Fatalf("timeout max progress = %d, want 0..%d", got.MaxProgress, wsprdFanoInputBits-1)
	}
}

func TestWSPRDFanoPartialOptionsKeepDefaults(t *testing.T) {
	normalized, err := normalizeFanoOptions(FanoOptions{MaxCyclesPerBit: 500})
	if err != nil {
		t.Fatal(err)
	}
	if normalized.MetricBias != wsprdFanoMetricBias {
		t.Errorf("metric bias = %.3f, want %.3f", normalized.MetricBias, wsprdFanoMetricBias)
	}
	if normalized.ThresholdStep != wsprdFanoThresholdDelta {
		t.Errorf("threshold step = %d, want %d", normalized.ThresholdStep, wsprdFanoThresholdDelta)
	}
	if normalized.MinRMS != wsprdFanoDefaultMinRMS {
		t.Errorf("minimum RMS = %.3f, want %.3f", normalized.MinRMS, wsprdFanoDefaultMinRMS)
	}
}

func BenchmarkWSPRDFanoDecode(b *testing.B) {
	word, err := wspr.PackType1("K1ABC", "FN42", 37)
	if err != nil {
		b.Fatal(err)
	}
	soft := softBytesForChannelSymbols(wspr.EncodeWord(word), 24, 232)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := DecodeSoftSymbols(soft, FanoOptions{}); err != nil {
			b.Fatal(err)
		}
	}
}

func TestParity32MatchesReference(t *testing.T) {
	values := []uint32{
		0, 1, 2, 3,
		0xffffffff, 0x80000000, 0x7fffffff,
		0xaaaaaaaa, 0x55555555,
	}

	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 100000; i++ {
		values = append(values, rng.Uint32())
	}

	for _, value := range values {
		var want byte
		for v := value; v != 0; v >>= 1 {
			want ^= byte(v & 1)
		}
		if got := parity32(value); got != want {
			t.Fatalf("parity32(%08x) = %d, want %d", value, got, want)
		}
	}
}
