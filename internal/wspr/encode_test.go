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

func TestNormalizeCallsign(t *testing.T) {
	valid := []struct {
		input string
		want  string
	}{
		{"PD2K", "PD2K  "},
		{"K1ABC", " K1ABC"},
		{"DL1ABC", "DL1ABC"},
		{"G4XYZ", " G4XYZ"},
		{"W1AW", " W1AW "},
		{"3D2CR", "3D2CR "},
		{"AA1ABC", "AA1ABC"},
		{"A1B", " A1B  "},
		{"pd2k", "PD2K  "},
	}

	for _, tc := range valid {
		got, err := normalizeCallsign(tc.input)
		if err != nil {
			t.Errorf("normalizeCallsign(%q) unexpectedly failed: %v", tc.input, err)
			continue
		}
		if got != tc.want {
			t.Errorf("normalizeCallsign(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}

	invalid := []string{
		"", "K1", "AB1", "K1ABCD", "K1ABC/P", "K1A2",
		"K1 A", "KAAABC", "AA1A2", "AA1A B", "AA1ABCX",
	}
	for _, input := range invalid {
		if _, err := normalizeCallsign(input); err == nil {
			t.Errorf("normalizeCallsign(%q) unexpectedly succeeded", input)
		}
	}
}

func TestNormalizeLocator(t *testing.T) {
	valid := []string{"JO21", "FN42", "AA00", "RR99", "jo21"}
	for _, input := range valid {
		if _, err := normalizeLocator(input); err != nil {
			t.Errorf("normalizeLocator(%q) unexpectedly failed: %v", input, err)
		}
	}

	invalid := []string{
		"", "JO2", "JO210", "SS00", "AA0A", "A000", "AA0000", "S000",
	}
	for _, input := range invalid {
		if _, err := normalizeLocator(input); err == nil {
			t.Errorf("normalizeLocator(%q) unexpectedly succeeded", input)
		}
	}
}

func TestEffectivePowerAllValues(t *testing.T) {
	want := []int{
		0, 0, 3, 3, 3, 7, 7, 7, 7, 10,
		10, 10, 13, 13, 13, 17, 17, 17, 17, 20,
		20, 20, 23, 23, 23, 27, 27, 27, 27, 30,
		30, 30, 33, 33, 33, 37, 37, 37, 37, 40,
		40, 40, 43, 43, 43, 47, 47, 47, 47, 50,
		50, 50, 53, 53, 53, 57, 57, 57, 57, 60,
		60,
	}

	for input, expected := range want {
		got, err := EffectivePower(input)
		if err != nil {
			t.Fatalf("EffectivePower(%d): %v", input, err)
		}
		if got != expected {
			t.Errorf("EffectivePower(%d) = %d, want %d", input, got, expected)
		}
	}
}

func TestEffectivePowerRejectsOutOfRange(t *testing.T) {
	for _, input := range []int{-1, 61} {
		if _, err := EffectivePower(input); err == nil {
			t.Errorf("EffectivePower(%d): expected out-of-range error", input)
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
