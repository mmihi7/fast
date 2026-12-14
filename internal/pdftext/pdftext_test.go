package pdftext

import (
	"os"
	"strings"
	"testing"
)

func TestExtractPDFReceipt(t *testing.T) {
	data, err := os.ReadFile("testdata/receipt.pdf")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	text, err := Extract(data)
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	for _, want := range []string{"MAMA NGINA STORE", "RECEIPT: 0001", "TOTAL:", "705.00"} {
		if !strings.Contains(text, want) {
			t.Errorf("extracted text missing %q; got %q", want, text)
		}
	}
}

func TestExtractRejectsNonPDF(t *testing.T) {
	if _, err := Extract([]byte("not a pdf")); err == nil {
		t.Fatal("expected an error for non-PDF bytes")
	}
}
