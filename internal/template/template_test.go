package template

import (
	"os"
	"path/filepath"
	"testing"
)

const retailReceipt = `NAIVAS SUPERMARKET
TILL 04
BREAD LOAF            60.00
MILK 1L              120.00
TOTAL                180.00
RECEIPT # T04-001
DATE 01/12/2026
`

func retailTemplate() Template {
	return Template{
		Version:   1,
		Name:      "Naivas Retail POS",
		FormatKey: "v1-test",
		Fields: Fields{
			Total:     `TOTAL\s+([\d,]+\.\d{2})`,
			ReceiptNo: `RECEIPT\s*#\s*([A-Z0-9-]+)`,
			Date:      `DATE\s+(\d{2}/\d{2}/\d{4})`,
		},
		Items: []ItemPattern{{
			Name:    "name-amount",
			Pattern: `^([A-Z][A-Za-z0-9 .'&/\\-]*?)\s{2,}([\d,]+\.\d{2})\s*$`,
			Groups:  []string{"name", "total"},
		}},
		Validate: Validate{SumItems: true, Tolerance: 1, RequireTotal: true},
	}
}

// The model's output must be executable: this is the whole contract.
func TestApplyTemplate(t *testing.T) {
	c, err := Compile(retailTemplate())
	if err != nil {
		t.Fatalf("compile: %v", err)
	}

	rec, conf, ok := c.Apply(retailReceipt)
	if !ok {
		t.Fatal("expected a parse")
	}
	if rec.Total != 180 {
		t.Errorf("total: got %v", rec.Total)
	}
	if rec.ReceiptNumber != "T04-001" {
		t.Errorf("receipt number: got %q", rec.ReceiptNumber)
	}
	if rec.Date != "01/12/2026" {
		t.Errorf("date: got %q", rec.Date)
	}
	if len(rec.Items) != 2 {
		t.Fatalf("items: got %d (%+v)", len(rec.Items), rec.Items)
	}
	if rec.Items[0].Name != "BREAD LOAF" || rec.Items[0].Total != 60 {
		t.Errorf("first item: %+v", rec.Items[0])
	}
	if conf < 0.9 {
		t.Errorf("confidence: got %v, want a clean parse", conf)
	}
}

// Arithmetic that does not reconcile must lower confidence, not be rejected:
// tax, discounts and deposits legitimately break the naive sum.
func TestApplyTemplateFlagsArithmeticMismatch(t *testing.T) {
	tpl := retailTemplate()
	c, err := Compile(tpl)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}

	broken := `BREAD LOAF            60.00
MILK 1L              120.00
TOTAL                999.00
`
	rec, conf, ok := c.Apply(broken)
	if !ok {
		t.Fatal("mismatch should still parse")
	}
	if rec.Total != 999 {
		t.Errorf("total: got %v", rec.Total)
	}
	if conf >= 0.9 {
		t.Errorf("confidence: got %v, want a downgrade for review", conf)
	}
}

// A parse with no total at all is not a parse.
func TestApplyTemplateRequiresTotal(t *testing.T) {
	c, err := Compile(retailTemplate())
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if _, _, ok := c.Apply("BREAD LOAF            60.00\n"); ok {
		t.Error("expected no parse without a total")
	}
}

// A wrong codepage is not fixable by repair rules, so the template carries it.
func TestTemplateCodepageIsRecorded(t *testing.T) {
	tpl := retailTemplate()
	tpl.Codepage = "cp437"
	c, err := Compile(tpl)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if c.T.Codepage != "cp437" {
		t.Errorf("codepage: got %q", c.T.Codepage)
	}
}

func TestCompileRejectsBadPatterns(t *testing.T) {
	bad := retailTemplate()
	bad.Items[0].Pattern = "([unclosed"
	if _, err := Compile(bad); err == nil {
		t.Error("expected a compile error for an invalid pattern")
	}

	empty := Template{Version: 1}
	if _, err := Compile(empty); err == nil {
		t.Error("expected a compile error for a template that extracts nothing")
	}

	future := retailTemplate()
	future.Version = 99
	if _, err := Compile(future); err == nil {
		t.Error("expected a compile error for an unsupported schema version")
	}
}

func TestStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)

	tpl := retailTemplate()
	if err := s.Save(tpl); err != nil {
		t.Fatalf("save: %v", err)
	}

	c, ok := s.Load(tpl.FormatKey)
	if !ok {
		t.Fatal("expected the template to load")
	}
	rec, _, ok := c.Apply(retailReceipt)
	if !ok || rec.Total != 180 {
		t.Errorf("loaded template parsed badly: %+v", rec)
	}

	keys, err := s.Keys()
	if err != nil {
		t.Fatalf("keys: %v", err)
	}
	if len(keys) != 1 || keys[0] != tpl.FormatKey {
		t.Errorf("keys: %v", keys)
	}

	if _, ok := s.Load("v1-absent"); ok {
		t.Error("absent key must not load")
	}
}

// Keys come from receipt content and server responses; they must never escape
// the template directory.
func TestStoreRejectsUnsafeKeys(t *testing.T) {
	s := NewStore(t.TempDir())
	tpl := retailTemplate()
	tpl.FormatKey = "../../etc/passwd"
	if err := s.Save(tpl); err == nil {
		t.Error("expected save to reject a traversal key")
	}
	if _, ok := s.Load("../../etc/passwd"); ok {
		t.Error("expected load to reject a traversal key")
	}
}

func TestStoreSaveDescriptorFromServer(t *testing.T) {
	s := NewStore(t.TempDir())
	desc := map[string]interface{}{
		"version":    1,
		"name":       "Naivas Retail POS",
		"format_key": "v1-desc",
		"fields": map[string]interface{}{
			"total": `TOTAL\s+([\d,]+\.\d{2})`,
		},
		"items": []interface{}{
			map[string]interface{}{
				"pattern": `^([A-Z][A-Za-z ]*?)\s{2,}([\d,]+\.\d{2})\s*$`,
				"groups":  []interface{}{"name", "total"},
			},
		},
	}

	c, err := s.SaveDescriptor("v1-desc", desc)
	if err != nil {
		t.Fatalf("save descriptor: %v", err)
	}
	if _, _, ok := c.Apply("BREAD LOAF      60.00\nTOTAL 60.00\n"); !ok {
		t.Error("descriptor from the server should parse")
	}

	if _, err := s.SaveDescriptor("v1-other", desc); err == nil {
		t.Error("expected a mismatch between descriptor key and requested key to fail")
	}
}

func TestStoreDisabled(t *testing.T) {
	s := NewStore("")
	if s.Enabled() {
		t.Error("empty dir must disable the store")
	}
	if _, ok := s.Load("v1-x"); ok {
		t.Error("disabled store must not load")
	}
	if err := s.Save(retailTemplate()); err == nil {
		t.Error("disabled store must not save")
	}
	_ = os.Remove(filepath.Join("templates", "x"))
}
