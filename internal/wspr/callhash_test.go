package wspr

import (
	"encoding/json"
	"os"
	"testing"
)

// These golden values were generated independently with a standalone C
// reference harness matching WSJT-X 2.7.0 lib/wsprd/nhash.c. The reference
// uses Jenkins lookup3, the WSPR seed 146, and returns the low 15 bits.
// See testdata/type3_hash_vectors.json for provenance and the source URL.
type type3HashVectorFile struct {
	Source    string `json:"source"`
	SourceURL string `json:"source_url"`
	Algorithm string `json:"algorithm"`
	Seed      uint32 `json:"seed"`
	Vectors   []struct {
		Callsign string `json:"callsign"`
		Hash15   uint16 `json:"hash15"`
	} `json:"vectors"`
}

func loadType3HashVectors(t *testing.T) type3HashVectorFile {
	t.Helper()

	data, err := os.ReadFile("testdata/type3_hash_vectors.json")
	if err != nil {
		t.Fatalf("read Type 3 hash vectors: %v", err)
	}

	var vectors type3HashVectorFile
	if err := json.Unmarshal(data, &vectors); err != nil {
		t.Fatalf("parse Type 3 hash vectors: %v", err)
	}
	if vectors.Seed != wsprCallHashSeed {
		t.Fatalf("reference seed = %d, implementation seed = %d", vectors.Seed, wsprCallHashSeed)
	}
	if len(vectors.Vectors) == 0 {
		t.Fatal("Type 3 hash vector file contains no vectors")
	}
	return vectors
}

func TestType3CallsignHashKnownVectors(t *testing.T) {
	vectors := loadType3HashVectors(t)

	for _, tc := range vectors.Vectors {
		t.Run(tc.Callsign, func(t *testing.T) {
			got := callsignHash15(tc.Callsign)
			if got != tc.Hash15 {
				t.Fatalf("callsignHash15(%q) = %d (0x%04x), want %d (0x%04x)",
					tc.Callsign, got, got, tc.Hash15, tc.Hash15)
			}
			if got > 0x7fff {
				t.Fatalf("hash %d exceeds the 15-bit Type 3 field", got)
			}
		})
	}
}

func TestType3CallsignHashNormalization(t *testing.T) {
	vectors := loadType3HashVectors(t)
	wantByCall := make(map[string]uint16, len(vectors.Vectors))
	for _, vector := range vectors.Vectors {
		wantByCall[vector.Callsign] = vector.Hash15
	}

	cases := []struct {
		input string
		want  string
	}{
		{"k1abc", "K1ABC"},
		{"  pj4/k1abc  ", "PJ4/K1ABC"},
		{"k1abc/p", "K1ABC/P"},
		{"K1ABC/QRP", "K1ABC/QRP"},
	}

	for _, tc := range cases {
		t.Run(tc.input, func(t *testing.T) {
			gotCall, err := normalizeType3Callsign(tc.input)
			if err != nil {
				t.Fatalf("normalizeType3Callsign(%q): %v", tc.input, err)
			}
			if gotCall != tc.want {
				t.Fatalf("normalized callsign = %q, want %q", gotCall, tc.want)
			}
			wantHash, ok := wantByCall[tc.want]
			if !ok {
				t.Fatalf("no independent hash vector for normalized callsign %q", tc.want)
			}
			if gotHash := callsignHash15(gotCall); gotHash != wantHash {
				t.Fatalf("normalized hash = %d, want %d", gotHash, wantHash)
			}
		})
	}

	// A slash is significant hash input: it must not be stripped when a
	// compound callsign is normalized for Type 3.
	if callsignHash15("PJ4/K1ABC") == callsignHash15("K1ABC") {
		t.Fatal("compound callsign hash unexpectedly equals its base callsign hash")
	}

	for _, invalid := range []string{"K1AB C", "K1ABC/P/Q", "K1ABC+P", "éK1ABC"} {
		if _, err := normalizeType3Callsign(invalid); err == nil {
			t.Errorf("normalizeType3Callsign(%q): expected error", invalid)
		}
	}
}

func TestPackType3UsesReferenceCallsignHash(t *testing.T) {
	vectors := loadType3HashVectors(t)
	wantByCall := make(map[string]uint16, len(vectors.Vectors))
	for _, vector := range vectors.Vectors {
		wantByCall[vector.Callsign] = vector.Hash15
	}

	cases := []struct {
		call  string
		grid  string
		power int
	}{
		{"K1ABC", "FN42AX", 37},
		{"PD2K", "JO21AA", 10},
		{"PJ4/K1ABC", "FK52UD", 37},
		{"K1ABC/P", "FN42AX", 23},
		{"K1ABC/QRP", "FN42AX", 37},
	}

	for _, tc := range cases {
		t.Run(tc.call, func(t *testing.T) {
			word, err := PackType3(tc.call, tc.grid, tc.power)
			if err != nil {
				t.Fatalf("PackType3(%q, %q, %d): %v", tc.call, tc.grid, tc.power, err)
			}

			normalized, err := normalizeType3Callsign(tc.call)
			if err != nil {
				t.Fatalf("normalizeType3Callsign(%q): %v", tc.call, err)
			}
			wantHash, ok := wantByCall[normalized]
			if !ok {
				t.Fatalf("no independent reference hash for %q", normalized)
			}

			// Type 3 places the 15-bit callsign hash in bits 7..21
			// of the low 22-bit field; the low seven bits encode power.
			type3Field := word & ((uint64(1) << 22) - 1)
			gotHash := uint16((type3Field >> 7) & 0x7fff)
			if gotHash != wantHash {
				t.Fatalf("packed Type 3 hash = %d, want reference value %d", gotHash, wantHash)
			}

			effectivePower, err := EffectivePower(tc.power)
			if err != nil {
				t.Fatalf("EffectivePower(%d): %v", tc.power, err)
			}
			if gotPowerMarker, wantPowerMarker := type3Field&0x7f, uint64(63-effectivePower); gotPowerMarker != wantPowerMarker {
				t.Fatalf("Type 3 power marker = %d, want %d", gotPowerMarker, wantPowerMarker)
			}
		})
	}
}
