package dsp

import (
	"math/rand"
	"testing"

	"github.com/petrvsrex/glenda-wspr/internal/wspr"
)

func TestDemodulate4FSKSoftAndFanoDecode(t *testing.T) {
	const (
		sampleRate       = 12000
		samplesPerSymbol = 8192
		centerHz         = 1500.0
	)
	wantWord, err := wspr.PackType1("PD2K", "JO21", 10)
	if err != nil {
		t.Fatal(err)
	}
	channelSymbols := wspr.EncodeWord(wantWord)
	samples := synthesizeSymbols(channelSymbols, sampleRate, samplesPerSymbol, centerHz)

	interleavedLLR, hardSymbols, confidence, err := Demodulate4FSKSoft(samples, sampleRate, samplesPerSymbol, centerHz, wspr.SyncSequence())
	if err != nil {
		t.Fatal(err)
	}
	if len(interleavedLLR) != wspr.SymbolCount || len(hardSymbols) != wspr.SymbolCount || len(confidence) != wspr.SymbolCount {
		t.Fatalf("soft demodulator returned unexpected lengths: llr=%d symbols=%d confidence=%d", len(interleavedLLR), len(hardSymbols), len(confidence))
	}

	codeBitLLR, err := wspr.DeinterleaveSoft(interleavedLLR)
	if err != nil {
		t.Fatal(err)
	}
	gotWord, _, err := wspr.FanoDecodeSoft(codeBitLLR, 0)
	if err != nil {
		t.Fatal(err)
	}
	if gotWord != wantWord {
		t.Fatalf("decoded word = 0x%013x, want 0x%013x", gotWord, wantWord)
	}
	message, err := wspr.UnpackWord(gotWord)
	if err != nil {
		t.Fatal(err)
	}
	if message.Type != 1 || message.Callsign != "PD2K" || message.Locator != "JO21" || message.PowerDBm != 10 {
		t.Fatalf("unexpected decoded message: %+v", message)
	}
}

func TestDemodulate4FSKSoftWithNoise(t *testing.T) {
	const (
		sampleRate       = 12000
		samplesPerSymbol = 8192
		centerHz         = 1503.2
	)
	wantWord, err := wspr.PackType1("K1ABC", "FN42", 37)
	if err != nil {
		t.Fatal(err)
	}
	channelSymbols := wspr.EncodeWord(wantWord)
	samples := synthesizeSymbols(channelSymbols, sampleRate, samplesPerSymbol, centerHz)
	rng := rand.New(rand.NewSource(20261225))
	for i := range samples {
		noise := rng.Intn(2401) - 1200
		value := int(samples[i]) + noise
		if value > 32767 {
			value = 32767
		} else if value < -32768 {
			value = -32768
		}
		samples[i] = int16(value)
	}

	interleavedLLR, _, _, err := Demodulate4FSKSoft(samples, sampleRate, samplesPerSymbol, centerHz, wspr.SyncSequence())
	if err != nil {
		t.Fatal(err)
	}
	codeBitLLR, err := wspr.DeinterleaveSoft(interleavedLLR)
	if err != nil {
		t.Fatal(err)
	}
	gotWord, _, err := wspr.FanoDecodeSoft(codeBitLLR, 0)
	if err != nil {
		t.Fatal(err)
	}
	if gotWord != wantWord {
		t.Fatalf("decoded word = 0x%013x, want 0x%013x", gotWord, wantWord)
	}
}

func TestDemodulate4FSKSoftAndFanoDecodeAllMessageTypes(t *testing.T) {
	const (
		sampleRate       = 12000
		samplesPerSymbol = 8192
		centerHz         = 1500.0
	)
	cases := []struct {
		name string
		word uint64
		want wspr.DecodedMessage
	}{
		{
			name: "type1",
			word: mustWordType1(t, "PD2K", "JO21", 10),
			want: wspr.DecodedMessage{Type: 1, Callsign: "PD2K", Locator: "JO21", PowerDBm: 10},
		},
		{
			name: "type2",
			word: mustWordType2(t, "PJ4/K1ABC", 37),
			want: wspr.DecodedMessage{Type: 2, Callsign: "PJ4/K1ABC", PowerDBm: 37},
		},
		{
			name: "type3",
			word: mustWordType3(t, "PJ4/K1ABC", "FK52UD", 37),
			want: wspr.DecodedMessage{Type: 3, Locator: "FK52UD", PowerDBm: 37, CallHash15: 0},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			samples := synthesizeSymbols(wspr.EncodeWord(tc.word), sampleRate, samplesPerSymbol, centerHz)
			interleavedLLR, _, _, err := Demodulate4FSKSoft(samples, sampleRate, samplesPerSymbol, centerHz, wspr.SyncSequence())
			if err != nil {
				t.Fatal(err)
			}
			codeBitLLR, err := wspr.DeinterleaveSoft(interleavedLLR)
			if err != nil {
				t.Fatal(err)
			}
			gotWord, _, err := wspr.FanoDecodeSoft(codeBitLLR, 0)
			if err != nil {
				t.Fatal(err)
			}
			got, err := wspr.UnpackWord(gotWord)
			if err != nil {
				t.Fatal(err)
			}
			if got.Type != tc.want.Type || got.Callsign != tc.want.Callsign || got.Locator != tc.want.Locator || got.PowerDBm != tc.want.PowerDBm {
				t.Fatalf("decoded message = %+v, want %+v", got, tc.want)
			}
			if tc.want.Type == 3 && got.CallHash15 != uint16(19735) {
				t.Fatalf("Type 3 hash = %d, want reference callsign hash", got.CallHash15)
			}
		})
	}
}

func mustWordType1(t *testing.T, call, grid string, power int) uint64 {
	t.Helper()
	word, err := wspr.PackType1(call, grid, power)
	if err != nil {
		t.Fatal(err)
	}
	return word
}

func mustWordType2(t *testing.T, call string, power int) uint64 {
	t.Helper()
	word, err := wspr.PackType2(call, power)
	if err != nil {
		t.Fatal(err)
	}
	return word
}

func mustWordType3(t *testing.T, call, grid string, power int) uint64 {
	t.Helper()
	word, err := wspr.PackType3(call, grid, power)
	if err != nil {
		t.Fatal(err)
	}
	return word
}
