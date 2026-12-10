package format

import "testing"

// Column-aligned qty-x receipts (an inkjet test receipt, common on A4
// "receipt" printouts) use "1x Name      250.00" with spaces instead of dot
// leaders. Without this shape a receipt parses as total-only and Tabeza shows
// "items not parsed".
const columnAlignedQtyX = `TABEZA CAFE
Nairobi, Kenya
------------------------------
1x Cappuccino              250.00
2x Samosa                  200.00
1x Mango Juice             180.00
------------------------------
Subtotal                   630.00
VAT 16%                    100.80
------------------------------
TOTAL                      730.80
Receipt #00142
26/07/2026 14:32
Thank you!
`

func TestExtractColumnAlignedQtyX(t *testing.T) {
	rec, err := Extract(columnAlignedQtyX)
	if err != nil {
		t.Fatal(err)
	}

	if rec.Shape.ItemKind != ItemQtyXNameAmount {
		t.Errorf("item kind = %q, want %q", rec.Shape.ItemKind, ItemQtyXNameAmount)
	}
	if len(rec.Items) != 3 {
		t.Fatalf("item count = %d, want 3 (%+v)", len(rec.Items), rec.Items)
	}
	if rec.Total != 730.80 {
		t.Errorf("total = %v, want 730.80", rec.Total)
	}
	if rec.Subtotal != 630 {
		t.Errorf("subtotal = %v, want 630", rec.Subtotal)
	}
	if rec.ReceiptNumber != "00142" {
		t.Errorf("receipt number = %q, want 00142", rec.ReceiptNumber)
	}

	want := []Item{
		{Name: "Cappuccino", Quantity: 1, Total: 250},
		{Name: "Samosa", Quantity: 2, Total: 200},
		{Name: "Mango Juice", Quantity: 1, Total: 180},
	}
	for i, w := range want {
		got := rec.Items[i]
		if got.Name != w.Name || got.Quantity != w.Quantity || got.Total != w.Total {
			t.Errorf("item %d = %+v, want %+v", i, got, w)
		}
	}
}

// Single spaces are prose, not columns: "2 x Beef Samosa 180" must not be
// guessed at. Guessing is worse than a total-only receipt.
func TestQtyXSingleSpacesStayUnknown(t *testing.T) {
	rec, err := Extract("BEEF JOINT\n2 x Beef Samosa 180\nTOTAL 180\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.Items) != 0 {
		t.Fatalf("expected no items for single-spaced prose, got %+v", rec.Items)
	}
}

// The dotted-leader shape predates this change and must keep working.
func TestQtyXDottedLeadersStillParse(t *testing.T) {
	rec, err := Extract("BEEF JOINT\n2 x Beef Samosa ....... 180\nTOTAL 180\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.Items) != 1 {
		t.Fatalf("item count = %d, want 1 (%+v)", len(rec.Items), rec.Items)
	}
	if got := rec.Items[0]; got.Name != "Beef Samosa" || got.Quantity != 2 || got.Total != 180 {
		t.Errorf("item = %+v", got)
	}
}
