package parser

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// ParsedReceipt is the structured output from parsing.
// FAST only extracts what's needed: items, quantities, prices, total, and receipt number (for audit).
// Venue bio-data (name, address, tax info, till/paybill) is already in the Settings page.
type ParsedReceipt struct {
	Items         []Item  `json:"items"`
	Total         float64 `json:"total"`
	ReceiptNumber string  `json:"receipt_number"`
}

// Item represents a single line item.
type Item struct {
	Name     string  `json:"name"`
	Quantity float64 `json:"quantity"`
	Price    float64 `json:"price"`
	Total    float64 `json:"total"`
}

// Parser handles receipt text extraction.
type Parser struct {
	templates []Template
}

// Template defines a regex-based fast path for a known POS format.
type Template struct {
	Name        string
	TotalRe     *regexp.Regexp
	ItemRe      *regexp.Regexp
	ReceiptNoRe *regexp.Regexp
}

// New creates a Parser with built-in templates.
func New() *Parser {
	return &Parser{
		templates: buildTemplates(),
	}
}

// Parse attempts regex templates on the receipt text.
// Returns (parsedJSON, confidence, error). Confidence 1.0 = matched, 0.0 = failed.
func (p *Parser) Parse(text string) (string, float64, error) {
	for _, tmpl := range p.templates {
		if result, ok := p.tryTemplate(tmpl, text); ok {
			data, _ := json.Marshal(result)
			return string(data), 1.0, nil
		}
	}

	return "", 0.0, fmt.Errorf("no template matched receipt text")
}

func (p *Parser) tryTemplate(tmpl Template, text string) (*ParsedReceipt, bool) {
	// Check if total regex matches at all
	if tmpl.TotalRe != nil && !tmpl.TotalRe.MatchString(text) {
		return nil, false
	}

	result := &ParsedReceipt{Items: []Item{}}

	if tmpl.TotalRe != nil {
		m := tmpl.TotalRe.FindStringSubmatch(text)
		if len(m) > 1 {
			result.Total = parseAmount(m[1])
		}
	}

	if tmpl.ReceiptNoRe != nil {
		m := tmpl.ReceiptNoRe.FindStringSubmatch(text)
		if len(m) > 1 {
			result.ReceiptNumber = strings.TrimSpace(m[1])
		}
	}

	if tmpl.ItemRe != nil {
		matches := tmpl.ItemRe.FindAllStringSubmatch(text, -1)
		for _, m := range matches {
			if len(m) >= 3 {
				item := Item{
					Name:  strings.TrimSpace(m[1]),
					Price: parseAmount(m[len(m)-1]),
				}
				if len(m) >= 4 {
					item.Quantity = parseAmount(m[2])
					item.Total = item.Price
					item.Price = item.Total / item.Quantity
				}
				result.Items = append(result.Items, item)
			}
		}
	}

	// Heuristic: if we got a total, consider it a match
	if result.Total > 0 {
		return result, true
	}
	return nil, false
}

func buildTemplates() []Template {
	return []Template{
		{
			Name:    "generic",
			TotalRe: regexp.MustCompile(`(?i)total[\s:]*[$KkEeSs]?\s*([0-9,]+\.[0-9]{2})`),
			ReceiptNoRe: regexp.MustCompile(`(?i)(?:receipt|invoice|bill|order)[\s#:]*([A-Za-z0-9\-]+)`),
			ItemRe:  regexp.MustCompile(`(?m)^\s*(.+?)\s+(\d+)\s*[@x]\s*\$?([0-9,]+\.[0-9]{2})\s*\$?([0-9,]+\.[0-9]{2})`),
		},
		{
			Name:    "kenyan",
			TotalRe: regexp.MustCompile(`(?i)TOTAL\s+[Kk]es\.?\s*([0-9,]+\.[0-9]{2})`),
			ReceiptNoRe: regexp.MustCompile(`(?i)(?:RCPT|RECEIPT|INV)\s*(?:NO|#)?[\s:]*([A-Za-z0-9\-]+)`),
			ItemRe:  regexp.MustCompile(`(?m)^\s*(.+)\s+[Kk]es\.?\s*([0-9,]+\.[0-9]{2})\s*$`),
		},
	}
}

func parseAmount(s string) float64 {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, ",", "")
	s = strings.ReplaceAll(s, "$", "")
	s = strings.TrimLeft(s, "KkEeSs. ")
	f, _ := strconv.ParseFloat(s, 64)
	return f
}