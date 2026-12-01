package format

import (
	"os"
	"path/filepath"
	"testing"
)

func readSample(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "receipts", name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(b)
}

// TestDeriveKeyGrouping asserts that receipts from the same POS format share a
// key, and that distinct formats produce distinct keys.
func TestDeriveKeyGrouping(t *testing.T) {
	co := []string{"CO-1.txt", "CO-2.txt", "CO-3.txt", "CO-4.txt", "CO-5.txt"}
	poposA := []string{"popos_receipt_01.txt"}
	poposB := []string{"popos_receipt_02.txt", "popos_receipt_03.txt", "popos_receipt_05.txt"}
	poposC := []string{"popos_receipt_04.txt"}

	groupKey := func(names []string) string {
		key := ""
		for _, n := range names {
			k := DeriveKey(readSample(t, n))
			if key == "" {
				key = k
			} else if k != key {
				t.Errorf("key mismatch within group for %s: got %s, want %s", n, k, key)
			}
		}
		return key
	}

	keys := map[string]string{
		"co":      groupKey(co),
		"popos_a": groupKey(poposA),
		"popos_b": groupKey(poposB),
		"popos_c": groupKey(poposC),
	}

	seen := map[string]string{}
	for group, k := range keys {
		if prev, dup := seen[k]; dup {
			t.Errorf("collision: group %q key %q equals group %q", group, k, prev)
		}
		seen[k] = group
	}
}

// TestExtractCO validates extraction on the multi-item Captain's Order format.
func TestExtractCO(t *testing.T) {
	rec, err := Extract(readSample(t, "CO-5.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if rec.Total != 12000 {
		t.Errorf("total = %v, want 12000", rec.Total)
	}
	if len(rec.Items) != 18 {
		t.Errorf("item count = %d, want 18", len(rec.Items))
	}
	first := rec.Items[0]
	if first.Name != "Tusker Lager 500ml" || first.Quantity != 6 || first.UnitPrice != 250 || first.Total != 1500 {
		t.Errorf("first item = %+v", first)
	}
	// Single-amount line implies unit == total, qty 1.
	for _, it := range rec.Items {
		if it.Name == "Ugali" && (it.Quantity != 4 || it.Total != 320) {
			t.Errorf("Ugali = %+v, want qty 4 total 320", it)
		}
	}
}

func TestExtractPoposA(t *testing.T) {
	rec, err := Extract(readSample(t, "popos_receipt_01.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if rec.Total != 3080 {
		t.Errorf("total = %v, want 3080", rec.Total)
	}
	if len(rec.Items) != 6 {
		t.Errorf("item count = %d, want 6", len(rec.Items))
	}
	if rec.ReceiptNumber != "POP-018472" {
		t.Errorf("receipt = %q, want POP-018472", rec.ReceiptNumber)
	}
}

func TestExtractPoposB(t *testing.T) {
	rec, err := Extract(readSample(t, "popos_receipt_03.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if rec.Total != 4000 {
		t.Errorf("total = %v, want 4000", rec.Total)
	}
	if len(rec.Items) != 6 {
		t.Errorf("item count = %d, want 6", len(rec.Items))
	}
	if rec.ReceiptNumber != "P-260721-0318" {
		t.Errorf("receipt = %q, want P-260721-0318", rec.ReceiptNumber)
	}
}

func TestExtractPoposC(t *testing.T) {
	rec, err := Extract(readSample(t, "popos_receipt_04.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if rec.Total != 3000 {
		t.Errorf("total = %v, want 3000", rec.Total)
	}
	if len(rec.Items) != 7 {
		t.Errorf("item count = %d, want 7", len(rec.Items))
	}
	if rec.ReceiptNumber != "78431" {
		t.Errorf("receipt = %q, want 78431", rec.ReceiptNumber)
	}
}

func TestExtractSubtotal(t *testing.T) {
	rec, err := Extract(readSample(t, "popos_receipt_05.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if rec.Total != 3300 || rec.Subtotal != 3300 || !rec.Shape.HasSubtotal {
		t.Errorf("total=%v subtotal=%v hasSubtotal=%v, want 3300/3300/true", rec.Total, rec.Subtotal, rec.Shape.HasSubtotal)
	}
}

// TestShapeStability asserts that value changes (table, count, names) do not
// change the shape of a fixed format.
func TestShapeStability(t *testing.T) {
	co1 := Detect(readSample(t, "CO-1.txt"))
	co5 := Detect(readSample(t, "CO-5.txt"))
	if co1.Key() != co5.Key() {
		t.Errorf("CO-1 and CO-5 differ despite being the same format")
	}
	if co1.ItemKind != ItemQtyNameUnitTotal {
		t.Errorf("CO item kind = %q, want %q", co1.ItemKind, ItemQtyNameUnitTotal)
	}
}
