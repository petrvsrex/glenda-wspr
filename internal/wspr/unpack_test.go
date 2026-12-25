package wspr

import "testing"

func TestUnpackWordType1(t *testing.T) {
	word, err := PackType1("PD2K", "JO21", 10)
	if err != nil {
		t.Fatal(err)
	}
	got, err := UnpackWord(word)
	if err != nil {
		t.Fatal(err)
	}
	if got.Type != 1 || got.Callsign != "PD2K" || got.Locator != "JO21" || got.PowerDBm != 10 {
		t.Fatalf("unexpected Type 1 message: %+v", got)
	}
}

func TestUnpackWordType2(t *testing.T) {
	cases := []struct {
		call string
		want string
	}{
		{"PJ4/K1ABC", "PJ4/K1ABC"},
		{"K1ABC/P", "K1ABC/P"},
		{"K1ABC/12", "K1ABC/12"},
	}
	for _, tc := range cases {
		t.Run(tc.call, func(t *testing.T) {
			word, err := PackType2(tc.call, 37)
			if err != nil {
				t.Fatal(err)
			}
			got, err := UnpackWord(word)
			if err != nil {
				t.Fatal(err)
			}
			if got.Type != 2 || got.Callsign != tc.want || got.PowerDBm != 37 || got.Locator != "" {
				t.Fatalf("unexpected Type 2 message: %+v", got)
			}
		})
	}
}

func TestUnpackWordType3(t *testing.T) {
	word, err := PackType3("PJ4/K1ABC", "FK52UD", 37)
	if err != nil {
		t.Fatal(err)
	}
	got, err := UnpackWord(word)
	if err != nil {
		t.Fatal(err)
	}
	if got.Type != 3 || got.Callsign != "" || got.Locator != "FK52UD" || got.PowerDBm != 37 {
		t.Fatalf("unexpected Type 3 message: %+v", got)
	}
	if got.CallHash15 != callsignHash15("PJ4/K1ABC") {
		t.Fatalf("Type 3 hash = %d, want %d", got.CallHash15, callsignHash15("PJ4/K1ABC"))
	}
}

func TestUnpackWordRejectsInvalidPayload(t *testing.T) {
	if _, err := UnpackWord(uint64(1) << 50); err == nil {
		t.Fatal("expected oversized payload to be rejected")
	}
	if _, err := UnpackWord(0); err == nil {
		t.Fatal("expected invalid payload to be rejected")
	}
}
