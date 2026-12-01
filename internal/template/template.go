// Package template executes the pattern a model generated for a POS format.
//
// This is the whole point of the server-side model: it runs once per format,
// reads a handful of sample receipts, and emits a template — codepage, repair
// rules, field patterns, item patterns. The agent stores that template and from
// then on parses deterministically and offline. No model at runtime, ever.
//
// A template is data, not code: it can be edited by hand, diffed, versioned and
// rolled back, which is what makes a model's output reviewable before it is
// trusted with money.
package template

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/tabeza/fast/internal/format"
)

// Template is the on-disk shape. Field names are stable: the server emits them
// and the agent reads them, so treat this as a wire contract.
type Template struct {
	// Version is the template schema version, not the format revision.
	Version int `json:"version"`
	// Name is a human label ("Naivas Retail POS"), for operators.
	Name string `json:"name,omitempty"`
	// FormatKey binds the template to a detected format. Empty means "apply to
	// anything", which is only useful for hand-written templates.
	FormatKey string `json:"format_key,omitempty"`
	// Codepage is the encoding of the captured bytes. When it differs from the
	// agent's configured codepage, the agent re-decodes the retained raw job
	// instead of trusting a decode that was already wrong.
	Codepage string `json:"codepage,omitempty"`
	// Repair is applied, in order, to the textified receipt before extraction.
	Repair []Rule `json:"repair,omitempty"`
	// Fields locates single values. Each pattern must expose the value as its
	// first capture group.
	Fields Fields `json:"fields,omitempty"`
	// Items lists candidate item-line patterns. The agent picks the one that
	// matches the most lines, so a format with two line shapes still works.
	Items []ItemPattern `json:"items,omitempty"`
	// Validate guards the money: a parse that does not add up is not trusted.
	Validate Validate `json:"validate,omitempty"`
}

// Rule is one ordered repair step (regexp replace).
type Rule struct {
	Pattern string `json:"pattern"`
	Replace string `json:"replace"`
}

// Fields are the single-value patterns.
type Fields struct {
	Total     string `json:"total,omitempty"`
	Subtotal  string `json:"subtotal,omitempty"`
	Tax       string `json:"tax,omitempty"`
	ReceiptNo string `json:"receipt_no,omitempty"`
	Date      string `json:"date,omitempty"`
}

// ItemPattern is one line shape.
//
// Groups names which capture group holds what, in order. Supported names:
// qty, name, unit, total, price. Unknown names are ignored, so a template can
// carry extra captures without breaking older agents.
type ItemPattern struct {
	Name    string   `json:"name,omitempty"`
	Pattern string   `json:"pattern"`
	Groups  []string `json:"groups"`
}

// Validate is the arithmetic sanity check.
type Validate struct {
	// SumItems requires the item totals to agree with the receipt total (or
	// subtotal when present) within Tolerance. A mismatch downgrades confidence
	// rather than rejecting: tax, discounts and deposits legitimately break the
	// simple sum, and staff review is the right place for those.
	SumItems  bool    `json:"sum_items,omitempty"`
	Tolerance float64 `json:"tolerance,omitempty"`
	// RequireTotal rejects a parse with no total line at all.
	RequireTotal bool `json:"require_total,omitempty"`
}

// Compiled is a template with its regular expressions built.
type Compiled struct {
	T      Template
	fields map[string]*regexp.Regexp
	items  []compiledItems
	repair []compiledRule
}

type compiledRule struct {
	re      *regexp.Regexp
	replace string
}

type compiledItems struct {
	pattern ItemPattern
	re      *regexp.Regexp
}

// Compile validates and builds a template. It fails loudly: a bad pattern is a
// bug in the generator, and silently skipping it would hide a broken format.
func Compile(t Template) (*Compiled, error) {
	if t.Version == 0 {
		t.Version = 1
	}
	if t.Version != 1 {
		return nil, fmt.Errorf("template: unsupported version %d", t.Version)
	}
	if len(t.Items) == 0 && t.Fields.Total == "" {
		return nil, fmt.Errorf("template: nothing to extract (no items and no total pattern)")
	}

	c := &Compiled{T: t, fields: map[string]*regexp.Regexp{}}

	for _, r := range t.Repair {
		if r.Pattern == "" {
			continue
		}
		re, err := regexp.Compile(r.Pattern)
		if err != nil {
			return nil, fmt.Errorf("template: repair pattern %q: %w", r.Pattern, err)
		}
		c.repair = append(c.repair, compiledRule{re: re, replace: r.Replace})
	}

	fieldSpecs := map[string]string{
		"total":      t.Fields.Total,
		"subtotal":   t.Fields.Subtotal,
		"tax":        t.Fields.Tax,
		"receipt_no": t.Fields.ReceiptNo,
		"date":       t.Fields.Date,
	}
	for name, spec := range fieldSpecs {
		if spec == "" {
			continue
		}
		re, err := regexp.Compile("(?im)" + spec)
		if err != nil {
			return nil, fmt.Errorf("template: %s pattern: %w", name, err)
		}
		c.fields[name] = re
	}

	for i, ip := range t.Items {
		if ip.Pattern == "" {
			return nil, fmt.Errorf("template: item pattern %d is empty", i)
		}
		re, err := regexp.Compile("(?m)" + ip.Pattern)
		if err != nil {
			return nil, fmt.Errorf("template: item pattern %d: %w", i, err)
		}
		c.items = append(c.items, compiledItems{pattern: ip, re: re})
	}

	return c, nil
}

// Apply runs the template over textified receipt text.
//
// Returns the receipt, a confidence in [0,1], and whether anything usable was
// extracted. Confidence is 0.95 for a clean, validated parse and lower when the
// arithmetic does not reconcile — the caller surfaces that, it does not hide it.
func (c *Compiled) Apply(text string) (*format.Receipt, float64, bool) {
	if strings.TrimSpace(text) == "" {
		return nil, 0, false
	}

	repaired := text
	for _, r := range c.repair {
		repaired = r.re.ReplaceAllString(repaired, r.replace)
	}

	rec := &format.Receipt{Items: []format.Item{}}
	rec.Total = c.amount("total", repaired)
	rec.Subtotal = c.amount("subtotal", repaired)
	rec.ReceiptNumber = c.text("receipt_no", repaired)
	rec.Date = c.text("date", repaired)
	rec.Shape = format.Detect(repaired)

	best := -1
	var bestItems []format.Item
	for _, ip := range c.items {
		items := extractItems(repaired, ip)
		if len(items) > best {
			best, bestItems = len(items), items
		}
	}
	if bestItems != nil {
		rec.Items = bestItems
	}

	if c.T.Validate.RequireTotal && rec.Total == 0 {
		return nil, 0, false
	}
	if len(rec.Items) == 0 && rec.Total == 0 {
		return nil, 0, false
	}

	confidence := 0.95
	if c.T.Validate.SumItems && len(rec.Items) > 0 {
		target := rec.Total
		if rec.Subtotal > 0 {
			target = rec.Subtotal
		}
		if target > 0 {
			sum := 0.0
			for _, it := range rec.Items {
				sum += it.Total
			}
			tol := c.T.Validate.Tolerance
			if tol <= 0 {
				tol = 1.0
			}
			if diff := sum - target; diff > tol || diff < -tol {
				// Do not reject: tax lines, discounts and deposits break the naive
				// sum. Mark it for review instead of guessing which side is wrong.
				confidence = 0.6
			}
		}
	}
	return rec, confidence, true
}

func (c *Compiled) amount(field, text string) float64 {
	re, ok := c.fields[field]
	if !ok {
		return 0
	}
	m := re.FindStringSubmatch(text)
	if len(m) < 2 {
		return 0
	}
	return parseAmount(m[1])
}

func (c *Compiled) text(field, text string) string {
	re, ok := c.fields[field]
	if !ok {
		return ""
	}
	m := re.FindStringSubmatch(text)
	if len(m) < 2 {
		return ""
	}
	return strings.TrimSpace(m[1])
}

// noiseLine are the labels that look exactly like an item line. A model-written
// item pattern will happily match "TOTAL 180.00" as name+amount, so the engine
// filters them out; a template cannot be trusted to have excluded every footer.
var noiseLine = regexp.MustCompile(`(?i)^(sub\s*-?\s*total|grand\s+total|total|vat|tax|catering|service\s+charge|discount|change|cash|tender|balance|amount\s+due|rounding|payment|card|mpesa|received)\b`)

func extractItems(text string, ip compiledItems) []format.Item {
	matches := ip.re.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return nil
	}

	var items []format.Item
	for _, m := range matches {
		it := format.Item{Quantity: 1}
		for i, name := range ip.pattern.Groups {
			// Group index is 1-based in regexp submatches; i indexes Groups.
			if i+1 >= len(m) {
				break
			}
			val := strings.TrimSpace(m[i+1])
			if val == "" {
				continue
			}
			switch strings.ToLower(name) {
			case "qty", "quantity":
				it.Quantity = parseAmount(val)
			case "name", "item", "description":
				it.Name = cleanName(val)
			case "unit", "price", "unitprice", "rate":
				it.UnitPrice = parseAmount(val)
			case "total", "amount", "line":
				it.Total = parseAmount(val)
			}
		}
		if it.Name == "" || it.Total == 0 {
			continue
		}
		if noiseLine.MatchString(it.Name) {
			continue
		}
		if it.Quantity <= 0 {
			it.Quantity = 1
		}
		if it.UnitPrice == 0 {
			it.UnitPrice = it.Total / it.Quantity
		}
		items = append(items, it)
	}
	return items
}

// cleanName strips the dot leaders and trailing punctuation receipts use to
// align prices, without touching the words.
func cleanName(s string) string {
	s = strings.TrimRight(s, ". ")
	s = strings.TrimSpace(s)
	s = regexp.MustCompile(`\s{2,}`).ReplaceAllString(s, " ")
	return s
}

// parseAmount understands "1,234.56", "1234.5", "1.234,56" is deliberately not
// supported: Kenyan receipts use a dot decimal.
func parseAmount(s string) float64 {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, ",", "")
	s = strings.TrimLeft(s, "KkSsHhEe$£")
	s = strings.TrimSpace(s)
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	return f
}
