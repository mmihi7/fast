package format

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	// "2 Tusker Lager 500ml Kes 250, Kes 500" and "1 Guinness Stout Kes 300".
	coItemRe = regexp.MustCompile(`(?i)^(\d+)\s+(.+?)\s+kes\s+([\d,]+)(?:\s*,\s*kes\s+([\d,]+))?$`)
	// "2 Tusker Lager 500ml 700.00".
	qtyNameAmountRe = regexp.MustCompile(`^(\d+)\s+(.+?)\s+([\d,]+(?:\.\d{2})?)$`)
	// "Tusker Cider 2 900".
	nameQtyAmountRe = regexp.MustCompile(`^(.+?)\s+(\d+)\s+([\d,]+)$`)
	// "2 x Beef Samosa .... 180".
	qtyXNameAmountRe = regexp.MustCompile(`^(\d+)\s*[x×]\s*(.+?)\.{2,}\s*([\d,]+)$`)
	// "1x Cappuccino              250.00" — the same qty-x shape but column
	// aligned instead of dot-led. Two or more spaces before the amount keep
	// prose like "2 x Beef Samosa 180" (single spaces) out of this pattern.
	qtyXNameSpaceAmountRe = regexp.MustCompile(`^(\d+)\s*[x×]\s*(.+?)\s{2,}([\d,]+(?:\.\d{2})?)$`)

	receiptNoRe      = regexp.MustCompile(`(?i)\b(receipt|invoice)\s*(?:no\.?|#|number)?\s*[:]?\s*([A-Za-z0-9\-]+)`)
	dateRe           = regexp.MustCompile(`(?i)\bdate\s*:?\s*(\d{1,2}[/\-]\d{1,2}[/\-]\d{2,4}|\d{1,2}[- ][A-Za-z]{3}[- ]\d{2,4}|\d{1,2}\s+[A-Za-z]{3}\s+\d{4})`)
	standaloneDateRe = regexp.MustCompile(`^(\d{1,2}[/\-]\d{1,2}[/\-]\d{2,4})`)
)

// Extract parses structured fields from a textified receipt using its detected
// Shape. It returns the receipt and the Shape that drove extraction.
func Extract(text string) (*Receipt, error) {
	lines := splitLines(text)
	shape := Detect(text)

	rec := &Receipt{
		Items: extractItems(lines, shape.ItemKind),
		Shape: shape,
	}
	_, rec.Total, shape.HasSubtotal, rec.Subtotal = detectTotal(lines)
	rec.ReceiptNumber = extractReceiptNumber(lines)
	rec.Date = extractDate(lines)
	return rec, nil
}

func extractItems(lines []string, kind ItemKind) []Item {
	items := []Item{}
	for _, line := range lines {
		if isNoise(line) {
			continue
		}
		if item, ok := matchItem(line, kind); ok {
			items = append(items, item)
		}
	}
	return items
}

// matchItem parses a single line into an Item using the given kind.
func matchItem(line string, kind ItemKind) (Item, bool) {
	switch kind {
	case ItemQtyNameUnitTotal:
		m := coItemRe.FindStringSubmatch(line)
		if m == nil {
			return Item{}, false
		}
		qty := parseAmount(m[1])
		unit := parseAmount(m[3])
		total := unit
		if m[4] != "" {
			total = parseAmount(m[4])
		}
		if qty == 0 {
			qty = 1
		}
		return Item{Name: cleanName(m[2]), Quantity: qty, UnitPrice: unit, Total: total}, true

	case ItemQtyNameAmount:
		m := qtyNameAmountRe.FindStringSubmatch(line)
		if m == nil {
			return Item{}, false
		}
		qty := parseAmount(m[1])
		if qty == 0 {
			qty = 1
		}
		return Item{Name: cleanName(m[2]), Quantity: qty, UnitPrice: 0, Total: parseAmount(m[3])}, true

	case ItemNameQtyAmount:
		m := nameQtyAmountRe.FindStringSubmatch(line)
		if m == nil {
			return Item{}, false
		}
		qty := parseAmount(m[2])
		if qty == 0 {
			qty = 1
		}
		return Item{Name: cleanName(m[1]), Quantity: qty, UnitPrice: 0, Total: parseAmount(m[3])}, true

	case ItemQtyXNameAmount:
		m := qtyXNameAmountRe.FindStringSubmatch(line)
		if m == nil {
			m = qtyXNameSpaceAmountRe.FindStringSubmatch(line)
		}
		if m == nil {
			return Item{}, false
		}
		qty := parseAmount(m[1])
		if qty == 0 {
			qty = 1
		}
		return Item{Name: cleanName(m[2]), Quantity: qty, UnitPrice: 0, Total: parseAmount(m[3])}, true

	default:
		return Item{}, false
	}
}

func extractReceiptNumber(lines []string) string {
	for _, line := range lines {
		if m := receiptNoRe.FindStringSubmatch(line); m != nil {
			return strings.TrimSpace(m[2])
		}
	}
	return ""
}

func extractDate(lines []string) string {
	for _, line := range lines {
		if m := dateRe.FindStringSubmatch(line); m != nil {
			return m[1]
		}
	}
	for _, line := range lines {
		if m := standaloneDateRe.FindStringSubmatch(line); m != nil {
			return m[1]
		}
	}
	return ""
}

func isNoise(line string) bool {
	if strings.Trim(line, "-=_. \t") == "" {
		return true
	}
	for _, rule := range labelRules {
		if rule.re.MatchString(line) {
			return true
		}
	}
	return false
}

func cleanName(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func parseAmount(s string) float64 {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, ",", "")
	f, _ := strconv.ParseFloat(s, 64)
	return f
}
