package format

import (
	"regexp"
	"sort"
	"strings"
)

// labelRule maps a header field label to its canonical name.
type labelRule struct {
	name string
	re   *regexp.Regexp
}

// labelRules detect header field labels. They are word-boundary based and do
// not require a colon, so they match both "Date: ..." and "Date ..." styles.
var labelRules = []labelRule{
	{"order_type", regexp.MustCompile(`(?i)\border\s*type\b`)},
	{"order", regexp.MustCompile(`(?i)\border\b`)},
	{"table_no", regexp.MustCompile(`(?i)\btable\b`)},
	{"captain", regexp.MustCompile(`(?i)\bcaptain\b`)},
	{"server", regexp.MustCompile(`(?i)\b(server|served\s*by)\b`)},
	{"cashier", regexp.MustCompile(`(?i)\bcashier\b`)},
	{"customer", regexp.MustCompile(`(?i)\b(customer|guest)\b`)},
	{"kra_pin", regexp.MustCompile(`(?i)\bkra\s*pin\b`)},
	{"pin", regexp.MustCompile(`(?i)\bpin\b`)},
	{"receipt_no", regexp.MustCompile(`(?i)\b(receipt|invoice|bill)\b`)},
	{"date", regexp.MustCompile(`(?i)\bdate\b`)},
	{"time", regexp.MustCompile(`(?i)\btime\b`)},
	{"phone", regexp.MustCompile(`(?i)\b(tel|phone)\b`)},
}

// DeriveKey normalizes the text, computes its Shape, and returns the stable key.
func DeriveKey(text string) string {
	return Detect(text).Key()
}

// Detect computes the structural Shape of a textified receipt.
func Detect(text string) Shape {
	lines := splitLines(text)

	var s Shape
	s.HeaderLabels = detectHeaderLabels(lines)
	s.ColumnSig = detectColumnSig(lines)
	s.ItemKind = detectItemKind(s.ColumnSig, lines)
	s.TotalStyle, _, s.HasSubtotal, _ = detectTotal(lines)

	return s
}

func splitLines(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	raw := strings.Split(text, "\n")
	lines := make([]string, 0, len(raw))
	for _, l := range raw {
		l = strings.TrimSpace(l)
		if l != "" {
			lines = append(lines, l)
		}
	}
	return lines
}

func detectHeaderLabels(lines []string) []string {
	seen := map[string]bool{}
	for _, line := range lines {
		for _, rule := range labelRules {
			if rule.re.MatchString(line) {
				seen[rule.name] = true
			}
		}
	}
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// canonicalToken maps a column-header token to a canonical form, or "" for
// tokens that are not column headers.
func canonicalToken(tok string) string {
	switch strings.ToUpper(strings.Trim(tok, ".:")) {
	case "QTY", "QUANTITY":
		return "qty"
	case "ITEM", "ITEMS", "DESCRIPTION", "DESC":
		return "item"
	case "AMOUNT", "AMT", "PRICE", "RATE":
		return "amount"
	case "KSH", "KES", "KSHS":
		return "ksh"
	default:
		return ""
	}
}

func detectColumnSig(lines []string) string {
	for _, line := range lines {
		tokens := strings.Fields(line)
		if len(tokens) < 2 {
			continue
		}
		var sig []string
		ok := true
		for _, t := range tokens {
			c := canonicalToken(t)
			if c == "" {
				ok = false
				break
			}
			sig = append(sig, c)
		}
		if ok && len(sig) >= 2 {
			return strings.Join(sig, " ")
		}
	}
	return ""
}

func detectItemKind(columnSig string, lines []string) ItemKind {
	switch {
	case columnSig == "qty item":
		return ItemQtyNameUnitTotal
	case strings.HasPrefix(columnSig, "qty item"):
		return ItemQtyNameAmount
	case strings.HasPrefix(columnSig, "item qty"),
		strings.HasPrefix(columnSig, "item "):
		return ItemNameQtyAmount
	}
	if columnSig == "" && hasQtyXPattern(lines) {
		return ItemQtyXNameAmount
	}
	return ItemUnknown
}

func hasQtyXPattern(lines []string) bool {
	for _, line := range lines {
		if qtyXNameAmountRe.MatchString(line) || qtyXNameSpaceAmountRe.MatchString(line) {
			return true
		}
	}
	return false
}

// detectTotal finds the total and optional subtotal, plus the total style.
func detectTotal(lines []string) (TotalStyle, float64, bool, float64) {
	var subtotal float64
	hasSubtotal := false

	for _, line := range lines {
		if m := subtotalRe.FindStringSubmatch(line); m != nil {
			subtotal = parseAmount(m[1])
			hasSubtotal = true
		}
	}

	for _, line := range lines {
		if m := totalColonKesRe.FindStringSubmatch(line); m != nil {
			return TotalColonKes, parseAmount(m[1]), hasSubtotal, subtotal
		}
		if m := totalKshRe.FindStringSubmatch(line); m != nil {
			return TotalKsh, parseAmount(m[1]), hasSubtotal, subtotal
		}
		if m := totalBareRe.FindStringSubmatch(line); m != nil {
			return TotalBare, parseAmount(m[1]), hasSubtotal, subtotal
		}
	}
	return TotalNone, 0, hasSubtotal, subtotal
}

var (
	subtotalRe      = regexp.MustCompile(`(?i)^\s*subtotal[\s:.]*([\d,]+(?:\.\d{2})?)`)
	totalColonKesRe = regexp.MustCompile(`(?i)\btotal\s*:\s*kes?\s*([\d,]+(?:\.\d{2})?)`)
	totalKshRe      = regexp.MustCompile(`(?i)\btotal\s*ksh\s*[.\s]*([\d,]+(?:\.\d{2})?)`)
	totalBareRe     = regexp.MustCompile(`(?i)^\s*total\s+([\d,]+(?:\.\d{2})?)\s*$`)
)
