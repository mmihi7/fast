// Package cloud is the FAST client for Tabeza's printer-family endpoints:
// online receipt parsing, template lookup, and template-sample submission.
package cloud

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Client talks to the venue's tabeza-staff instance over HTTPS with a
// venue-scoped bearer key.
type Client struct {
	parseEndpoint   string
	lookupEndpoint  string
	submitEndpoint  string
	apiKey          string
	barID           string
	http            *http.Client
}

// New builds a client, deriving the parse/lookup/submit endpoints from the
// relay endpoint (e.g. https://host/api/printer/relay).
func New(relayEndpoint, apiKey, barID string) *Client {
	base := deriveBase(relayEndpoint)
	return &Client{
		parseEndpoint:  base + "/parse",
		lookupEndpoint: base + "/templates/lookup",
		submitEndpoint: base + "/templates/submit",
		apiKey:         apiKey,
		barID:          barID,
		http:           &http.Client{Timeout: 30 * time.Second},
	}
}

// deriveBase strips the trailing "/relay" path segment.
func deriveBase(relay string) string {
	s := strings.TrimRight(relay, "/")
	if i := strings.LastIndex(s, "/"); i >= 0 {
		return s[:i]
	}
	return s
}

// Template is a promoted receipt-format descriptor returned by lookup.
type Template struct {
	FormatKey   string                 `json:"format_key"`
	Descriptor  map[string]interface{} `json:"descriptor"`
	Status      string                 `json:"status"`
	SampleCount int                    `json:"sample_count"`
	Version     int                    `json:"version"`
}

// ParseResult is the structured output of the online parse endpoint.
type ParseResult struct {
	Items         []map[string]interface{} `json:"items"`
	Subtotal      float64                  `json:"subtotal"`
	Total         float64                  `json:"total"`
	ReceiptNumber string                   `json:"receiptNumber"`
	Date          string                   `json:"date"`
	FormatKey     string                   `json:"formatKey"`
	Source        string                   `json:"source"`
}

type lookupResponse struct {
	Success  bool      `json:"success"`
	Template *Template `json:"template"`
}

type parseResponse struct {
	Success       bool                     `json:"success"`
	Items         []map[string]interface{} `json:"items"`
	Subtotal      float64                  `json:"subtotal"`
	Total         float64                  `json:"total"`
	ReceiptNumber string                   `json:"receiptNumber"`
	Date          string                   `json:"date"`
	FormatKey     string                   `json:"formatKey"`
	Source        string                   `json:"source"`
	Error         string                   `json:"error"`
}

type submitResponse struct {
	Success  bool   `json:"success"`
	Error    string `json:"error"`
}

// LookupTemplate asks Tabeza for a promoted template for a format key.
// It returns (nil, nil) when the format is unknown.
func (c *Client) LookupTemplate(ctx context.Context, formatKey string) (*Template, error) {
	req, err := http.NewRequestWithContext(ctx, "GET",
		fmt.Sprintf("%s?formatKey=%s&barId=%s", c.lookupEndpoint, formatKey, c.barID), nil)
	if err != nil {
		return nil, err
	}
	c.auth(req)

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var out lookupResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	if !out.Success {
		return nil, fmt.Errorf("lookup failed: status %d", resp.StatusCode)
	}
	return out.Template, nil
}

// Parse asks Tabeza to parse an unknown receipt format online.
func (c *Client) Parse(ctx context.Context, rawText, formatKey string) (*ParseResult, error) {
	body, _ := json.Marshal(map[string]string{
		"barId":     c.barID,
		"rawText":   rawText,
		"formatKey": formatKey,
	})
	req, err := http.NewRequestWithContext(ctx, "POST", c.parseEndpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	c.auth(req)

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var out parseResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	if !out.Success {
		return nil, fmt.Errorf("parse failed: %s", out.Error)
	}
	return &ParseResult{
		Items:         out.Items,
		Subtotal:      out.Subtotal,
		Total:         out.Total,
		ReceiptNumber: out.ReceiptNumber,
		Date:          out.Date,
		FormatKey:     out.FormatKey,
		Source:        out.Source,
	}, nil
}

// SubmitSample uploads a validated extraction as a format sample.
func (c *Client) SubmitSample(ctx context.Context, formatKey string, descriptor, extracted interface{}, rawText, source string) error {
	body, _ := json.Marshal(map[string]interface{}{
		"barId":      c.barID,
		"formatKey":  formatKey,
		"descriptor": descriptor,
		"extracted":  extracted,
		"rawText":    rawText,
		"source":     source,
	})
	req, err := http.NewRequestWithContext(ctx, "POST", c.submitEndpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	c.auth(req)

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	var out submitResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return err
	}
	if !out.Success {
		return fmt.Errorf("submit failed: %s", out.Error)
	}
	return nil
}

func (c *Client) auth(req *http.Request) {
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
}
