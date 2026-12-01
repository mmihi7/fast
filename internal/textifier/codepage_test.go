package textifier

import "testing"

// The codepage decides whether a high byte is "ß" or "á". Getting this wrong is
// the difference between a parse and mojibake, so both tables must be exact.
func TestCodePageTables(t *testing.T) {
	if got := CodePage437Len(); got != 128 {
		t.Fatalf("CP437 table covers %d runes, want 128 (0x80-0xFF)", got)
	}

	cp437 := New("cp437", "thermal")
	cp1252 := New("windows-1252", "thermal")

	cases := []struct {
		b      byte
		cp437  string
		cp1252 string
	}{
		{0xE1, "ß", "á"},
		{0x9C, "£", "œ"},
		{0xF8, "°", "ø"},
	}

	for _, tc := range cases {
		got437, _ := cp437.Convert([]byte{tc.b})
		if got437 != tc.cp437 {
			t.Errorf("cp437 0x%02X: got %q want %q", tc.b, got437, tc.cp437)
		}
		got1252, _ := cp1252.Convert([]byte{tc.b})
		if got1252 != tc.cp1252 {
			t.Errorf("windows-1252 0x%02X: got %q want %q", tc.b, got1252, tc.cp1252)
		}
	}
}

func TestUTF8Decoding(t *testing.T) {
	tf := New("utf-8", "thermal")
	out, err := tf.Convert([]byte("BREAD \u00a3500"))
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	if out != "BREAD \u00a3500" {
		t.Errorf("utf-8 decode: got %q", out)
	}
}
