package template

import (
	"encoding/json"
	"testing"
)

// Descriptor produced by the receipt-learning LLM for the MAMA NGINA STORE
// layout (format v1-04c9e7…). Regression fixture: it must compile and parse
// the samples it was generated from.
const kimiDescriptor = `{
  "items": [{"name":"item","groups":["qty","name","unit","total"],
    "pattern":"^(\\d+)\\s+x\\s+(.+?)(?:\\s+(\\d+[a-zA-Z]+))?\\s+Ksh\\s+([\\d,]+\\.\\d{2})$"}],
  "fields": {
    "tax":"TAX:\\s*Ksh\\s*([\\d,]+\\.\\d{2})",
    "date":"DATE:\\s*(\\d{2}/\\d{2}/\\d{4})",
    "total":"TOTAL:\\s*Ksh\\s*([\\d,]+\\.\\d{2})",
    "subtotal":"SUBTOTAL:\\s*Ksh\\s*([\\d,]+\\.\\d{2})",
    "receipt_no":"RECEIPT:\\s*(\\d+)"
  },
  "repair": [], "version": 1, "codepage": "windows-1252",
  "validate": {"sum_items": true, "tolerance": 1, "require_total": true},
  "format_key": "v1-fixture-mama-ngina"
}`

const mamaNginaReceipt = `MAMA NGINA STORE
RECEIPT: 0001
DATE: 14/12/2026
--------------------------------
2 x Unga 2kg        Ksh 460.00
1 x Milk 500ml      Ksh 65.00
3 x Bread           Ksh 180.00
--------------------------------
TOTAL:              Ksh 705.00
`

func TestKimiGeneratedDescriptorCompilesAndParses(t *testing.T) {
	var tpl Template
	if err := json.Unmarshal([]byte(kimiDescriptor), &tpl); err != nil {
		t.Fatalf("unmarshal descriptor: %v", err)
	}
	c, err := Compile(tpl)
	if err != nil {
		t.Fatalf("compile descriptor: %v", err)
	}
	rec, conf, ok := c.Apply(mamaNginaReceipt)
	if !ok {
		t.Fatal("expected the descriptor to parse its own sample")
	}
	if rec.Total != 705 {
		t.Errorf("total = %v, want 705", rec.Total)
	}
	if len(rec.Items) != 3 {
		t.Fatalf("items = %d, want 3 (%+v)", len(rec.Items), rec.Items)
	}
	if rec.ReceiptNumber != "0001" {
		t.Errorf("receipt no = %q", rec.ReceiptNumber)
	}
	if conf < 0.9 {
		t.Errorf("confidence = %v, want >= 0.9", conf)
	}
}
