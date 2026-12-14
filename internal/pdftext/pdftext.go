// Package pdftext extracts plain text from PDF receipt print jobs.
//
// Some POS setups (and browser/print-to-PDF flows) hand Docket a PDF instead of
// raw ESC/POS or plain text. Capturing the PDF bytes as if they were text gives
// latin1 garbage that can never be parsed or learned. Extracting the text here
// feeds the PDF through the same receipt pipeline as a text job.
//
// Scanned / image-only PDFs yield empty text; callers fall back to the existing
// learning behaviour (keep the raw bytes, mark learning).
package pdftext

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/ledongthuc/pdf"
)

// Extract returns the concatenated plain text of all pages.
// An empty string with nil error means the PDF has no extractable text.
func Extract(data []byte) (string, error) {
	if len(data) == 0 {
		return "", nil
	}
	r, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("pdf open: %w", err)
	}
	var b strings.Builder
	pages := r.NumPage()
	for i := 1; i <= pages; i++ {
		p := r.Page(i)
		if p.V.IsNull() {
			continue
		}
		text, terr := p.GetPlainText(nil)
		if terr != nil {
			continue
		}
		if strings.TrimSpace(text) == "" {
			continue
		}
		b.WriteString(text)
		if !strings.HasSuffix(text, "\n") {
			b.WriteString("\n")
		}
	}
	return strings.TrimSpace(b.String()), nil
}
