package syncer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/tabeza/fast/internal/logger"
	"github.com/tabeza/fast/internal/queue"
)

// Syncer pushes queued receipts to the venue's tabeza-staff instance.
type Syncer struct {
	queue             *queue.Queue
	client            *http.Client
	endpoint          string
	heartbeatEndpoint string
	deviceID          string
	barID             string
	version           string
	batchSize         int
	maxRetries        int
	interval          time.Duration
	log               *logger.Logger
	stop              chan struct{}
}

// New creates a Syncer.
func New(q *queue.Queue, endpoint, deviceID, barID, version string, log *logger.Logger) *Syncer {
	// Derive heartbeat endpoint from cloud endpoint
	// e.g. https://tabeza.co.ke/api/printer/relay -> https://tabeza.co.ke/api/printer/heartbeat
	heartbeatEndpoint := endpoint
	if i := len(endpoint) - 1; i > 0 && endpoint[i] == '/' {
		heartbeatEndpoint = endpoint[:len(endpoint)-1]
	}
	// Replace last path segment: .../relay -> .../heartbeat
	if idx := len(heartbeatEndpoint); idx > 0 {
		// Find last slash and replace segment
		for i := len(heartbeatEndpoint) - 1; i >= 0; i-- {
			if heartbeatEndpoint[i] == '/' {
				heartbeatEndpoint = heartbeatEndpoint[:i] + "/heartbeat"
				break
			}
		}
	}

	return &Syncer{
		queue:             q,
		client:            &http.Client{Timeout: 30 * time.Second},
		endpoint:          endpoint,
		heartbeatEndpoint: heartbeatEndpoint,
		deviceID:          deviceID,
		barID:             barID,
		version:           version,
		batchSize:         50,
		maxRetries:        5,
		interval:          30 * time.Second,
		log:               log,
		stop:              make(chan struct{}),
	}
}

// Start begins the background sync loop.
func (s *Syncer) Start() {
	go s.loop()
}

func (s *Syncer) loop() {
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()

	s.tick()

	for {
		select {
		case <-ticker.C:
			s.tick()
		case <-s.stop:
			return
		}
	}
}

func (s *Syncer) tick() {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	receipts, err := s.queue.Pending(ctx, s.batchSize)
	if err != nil {
		s.log.Error("syncer: failed to fetch pending", map[string]interface{}{"error": err.Error()})
		return
	}
	if len(receipts) == 0 {
		return
	}

	s.log.Info("syncer: uploading batch", map[string]interface{}{"count": len(receipts)})

	for _, r := range receipts {
		if err := s.uploadOne(ctx, r); err != nil {
			s.log.Warn("syncer: upload failed", map[string]interface{}{
				"receipt_id": r.ID,
				"error":      err.Error(),
			})
			if qerr := s.queue.MarkFailed(ctx, r.ID, err.Error(), s.maxRetries); qerr != nil {
				s.log.Error("syncer: mark failed", map[string]interface{}{"error": qerr.Error()})
			}
			continue
		}
		if err := s.queue.MarkSynced(ctx, r.ID); err != nil {
			s.log.Error("syncer: mark synced", map[string]interface{}{"error": err.Error()})
		}
	}
}

// ParsedItem matches the parser's Item output.
type ParsedItem struct {
	Name     string  `json:"name"`
	Quantity float64 `json:"quantity"`
	Price    float64 `json:"price"`
	Total    float64 `json:"total"`
}

// ParsedLevy matches the parser's Levy output.
type ParsedLevy struct {
	Name   string  `json:"name"`
	Amount float64 `json:"amount"`
}

// ParsedReceipt matches the parser's full output.
type ParsedReceipt struct {
	Items         []ParsedItem `json:"items"`
	Subtotal      float64      `json:"subtotal"`
	TaxAmount     float64      `json:"tax_amount"`
	TaxType       string       `json:"tax_type"`
	TaxPin        string       `json:"tax_pin"`
	Levies        []ParsedLevy `json:"levies"`
	Total         float64      `json:"total"`
	ReceiptNumber string       `json:"receipt_number"`
	Date          string       `json:"date"`
	Currency      string       `json:"currency"`
	VendorName    string       `json:"vendor_name"`
	VendorAddress string       `json:"vendor_address"`
	VendorPhone   string       `json:"vendor_phone"`
	VendorCity    string       `json:"vendor_city"`
}

func (s *Syncer) uploadOne(ctx context.Context, r queue.Receipt) error {
	// Parse the structured JSON from the parser
	var parsed ParsedReceipt
	if r.ParsedJSON.Valid && r.ParsedJSON.String != "" {
		if err := json.Unmarshal([]byte(r.ParsedJSON.String), &parsed); err != nil {
			s.log.Warn("syncer: failed to unmarshal parsed_json", map[string]interface{}{
				"error": err.Error(),
				"raw":   r.ParsedJSON.String,
			})
			// Continue with empty parsed data — tabeza-staff will handle review
		}
	}

	// Determine parser type for metadata
	parserType := "ollama"
	if r.Confidence >= 1.0 {
		parserType = "regex"
	} else if r.Confidence == 0 {
		parserType = "manual"
	}

	// Map confidence score to tabeza-staff's string enum
	parserConfidence := "low"
	if r.Confidence >= 1.0 {
		parserConfidence = "high"
	} else if r.Confidence >= 0.7 {
		parserConfidence = "medium"
	}

	// Generate idempotency key: hash of bar_id + receipt_number + total
	idempotencyInput := fmt.Sprintf("%s:%s:%.2f", r.BarID, parsed.ReceiptNumber, parsed.Total)
	idempotencyKey := sha256Hash(idempotencyInput)

	// Build payload matching tabeza-staff POST /api/printer/relay PrintJobPayload interface
	payload := map[string]interface{}{
		"barId":     r.BarID,
		"driverId":  s.deviceID,
		"timestamp": r.CapturedAt.Format(time.RFC3339),

		// Structured parsed data — FAST does parsing locally, sends JSON
		"parsedData": map[string]interface{}{
			"items":          parsed.Items,
			"subtotal":       parsed.Subtotal,
			"taxAmount":      parsed.TaxAmount,
			"taxType":        parsed.TaxType,
			"taxPin":         parsed.TaxPin,
			"levies":         parsed.Levies,
			"total":          parsed.Total,
			"receiptNumber":  parsed.ReceiptNumber,
			"date":           parsed.Date,
			"currency":       parsed.Currency,
			"vendorName":     parsed.VendorName,
			"vendorAddress":  parsed.VendorAddress,
			"vendorPhone":    parsed.VendorPhone,
			"vendorCity":     parsed.VendorCity,
			"rawText":        r.RawText,
			"confidence":     parserConfidence,
		},

		// Full raw text for debugging / re-parse
		"rawText":      r.RawText,
		"printerName":  "FAST Interceptor",
		"documentName": parsed.ReceiptNumber,

		"metadata": map[string]interface{}{
			"source":             "fast",
			"jobId":              idempotencyKey,
			"parsing_confidence": parserConfidence,
			"parsing_method":     parserType,
			"parser_confidence":  r.Confidence,
			"device_id":          s.deviceID,
		},
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal payload: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", s.endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK, http.StatusCreated:
		return nil
	default:
		return fmt.Errorf("server returned %d", resp.StatusCode)
	}
}

// Stop halts the sync loop.
func (s *Syncer) Stop() {
	close(s.stop)
}

func sha256Hash(input string) string {
	h := sha256.New()
	h.Write([]byte(input))
	return hex.EncodeToString(h.Sum(nil))[:32]
}