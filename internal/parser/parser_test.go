package parser

import (
	"testing"
)

func TestParseAmount(t *testing.T) {
	tests := []struct {
		input string
		want  float64
	}{
		{"10.00", 10.00},
		{"$10.00", 10.00},
		{"1,234.56", 1234.56},
		{"  50.99  ", 50.99},
		{"", 0},
		{"abc", 0},
	}

	for _, tt := range tests {
		got := parseAmount(tt.input)
		if got != tt.want {
			t.Errorf("parseAmount(%q) = %v, want %v", tt.input, got, tt.want)
		}
	}
}

func TestTemplateGeneric(t *testing.T) {
	p := New("", "")
	text := `TABEZA CAFE
1x Cappuccino        250.00
2x Samosa            200.00
Subtotal             450.00
Tax                  72.00
TOTAL                522.00`

	jsonStr, conf, err := p.Parse(text)
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}
	if conf != 1.0 {
		t.Errorf("expected confidence 1.0 for regex match, got %v", conf)
	}
	if jsonStr == "" {
		t.Error("expected non-empty JSON output")
	}
	t.Logf("Output: %s", jsonStr)
}

func TestTemplateSimple(t *testing.T) {
	p := New("", "")
	text := `Item A       10.00
Item B       20.00
VAT          4.80
TOTAL        34.80`

	jsonStr, conf, err := p.Parse(text)
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}
	if conf != 1.0 {
		t.Errorf("expected confidence 1.0, got %v", conf)
	}
	t.Logf("Output: %s", jsonStr)
}
