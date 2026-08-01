package textifier

import (
	"strings"
	"testing"
)

func TestConvertThermal(t *testing.T) {
	txt := New("windows-1252", "thermal")

	data := []byte{
		0x1B, '@',
		0x1B, 'E', 1,
		'T', 'A', 'B', 'E', 'Z', 'A', '\n',
		0x1B, 'E', 0,
		'1', 'x', ' ', 'C', 'o', 'f', 'f', 'e', 'e', '\n',
		0x1D, 'V', 1,
	}

	result, err := txt.Convert(data)
	if err != nil {
		t.Fatalf("convert failed: %v", err)
	}

	if !strings.Contains(result, "TABEZA") {
		t.Errorf("expected 'TABEZA' in output, got: %q", result)
	}
	if !strings.Contains(result, "1x Coffee") {
		t.Errorf("expected '1x Coffee' in output, got: %q", result)
	}
	if strings.Contains(result, string([]byte{0x1B, '@'})) {
		t.Error("ESC sequences should be stripped")
	}
	t.Logf("Output: %q", result)
}

func TestConvertInkjet(t *testing.T) {
	txt := New("windows-1252", "inkjet")

	data := []byte{
		0x1B, '@',
		0x1B, 'x', 1,
		'T', 'A', 'B', 'E', 'Z', 'A', '\r', '\n',
		'1', 'x', ' ', 'C', 'o', 'f', 'f', 'e', 'e', '\r', '\n',
		0x0C,
	}

	result, err := txt.Convert(data)
	if err != nil {
		t.Fatalf("convert failed: %v", err)
	}

	if !strings.Contains(result, "TABEZA") {
		t.Errorf("expected 'TABEZA' in output, got: %q", result)
	}
	if strings.Contains(result, string([]byte{0x1B, '@'})) {
		t.Error("ESC sequences should be stripped")
	}
	t.Logf("Output: %q", result)
}

func TestConvertEmpty(t *testing.T) {
	txt := New("windows-1252", "thermal")
	result, err := txt.Convert([]byte{})
	if err != nil {
		t.Fatalf("convert failed: %v", err)
	}
	if result != "" {
		t.Errorf("expected empty string, got %q", result)
	}
}
