package wspr

import (
	"strings"
	"testing"
)

func TestEncodeType1KnownVector(t *testing.T) {
	// Reference vector generated from the published WSPR Type 1 encoding
	// algorithm for K1ABC FN42 37.
	const want = "330020001020131222100323133220200032012322002232110233210221321222033030301210212032132003323032203020201023021112330231212221332000010320132222202332323220031222"

	got, err := EncodeType1("K1ABC", "FN42", 37)
	if err != nil {
		t.Fatalf("EncodeType1: %v", err)
	}
	if len(got) != SymbolCount {
		t.Fatalf("got %d symbols, want %d", len(got), SymbolCount)
	}
	var b strings.Builder
	for _, symbol := range got {
		if symbol > 3 {
			t.Fatalf("symbol out of range: %d", symbol)
		}
		b.WriteByte('0' + symbol)
	}
	if b.String() != want {
		t.Fatalf("symbol vector mismatch\n got: %s\nwant: %s", b.String(), want)
	}
}

func TestPackType1KnownFields(t *testing.T) {
	word, err := PackType1("K1ABC", "FN42", 37)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := word, uint64(1086526031934565); got != want {
		t.Fatalf("word = %d, want %d", got, want)
	}
}

func TestPowerCorrection(t *testing.T) {
	cases := []struct{ input, want int }{
		{0, 0}, {1, 0}, {2, 3}, {3, 3}, {4, 3}, {5, 7},
		{20, 20}, {22, 23}, {24, 23}, {25, 27}, {37, 37}, {60, 60},
	}
	for _, tc := range cases {
		got, err := EffectivePower(tc.input)
		if err != nil {
			t.Fatalf("EffectivePower(%d): %v", tc.input, err)
		}
		if got != tc.want {
			t.Errorf("EffectivePower(%d) = %d, want %d", tc.input, got, tc.want)
		}
	}
}

func TestInvalidInput(t *testing.T) {
	cases := []struct {
		call, grid string
		power      int
	}{
		{"K1ABC/P", "FN42", 37},
		{"K1ABC", "ZZ99", 37},
		{"K1ABC", "FN4", 37},
		{"K1ABC", "FN42", 61},
	}
	for _, tc := range cases {
		if _, err := EncodeType1(tc.call, tc.grid, tc.power); err == nil {
			t.Errorf("EncodeType1(%q, %q, %d) expected error", tc.call, tc.grid, tc.power)
		}
	}
}
