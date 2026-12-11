package syncer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/tabeza/fast/internal/config"
	"github.com/tabeza/fast/internal/format"
	"github.com/tabeza/fast/internal/logger"
	"github.com/tabeza/fast/internal/queue"
)

// Syncer pushes queued receipts to the venue's tabeza-staff instance.
type Syncer struct {
	queue             *queue.Queue
	cfg               *config.Config
	client            *http.Client
	endpoint          string
	heartbeatEndpoint string
	deviceID          string
	barID             string
	apiKey            string
	version           string
	batchSize         int
	interval          time.Duration
	log               *logger.Logger
	stop              chan struct{}

	mu        sync.Mutex
	formatKey string
}

// New creates a Syncer.
func New(q *queue.Queue, cfg *config.Config, endpoint, apiKey, deviceID, barID, version string, log *logger.Logger) *Syncer {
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
		cfg:               cfg,
		client:            &http.Client{Timeout: 30 * time.Second},
		endpoint:          endpoint,
		heartbeatEndpoint: heartbeatEndpoint,
		deviceID:          deviceID,
		barID:             barID,
		apiKey:            apiKey,
		version:           version,
		batchSize:         50,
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
			if qerr := s.queue.MarkFailed(ctx, r.ID, err.Error(), !isRetryable(err)); qerr != nil {
				s.log.Error("syncer: mark failed", map[string]interface{}{"error": qerr.Error()})
			}
			continue
		}
		if err := s.queue.MarkSynced(ctx, r.ID); err != nil {
			s.log.Error("syncer: mark synced", map[string]interface{}{"error": err.Error()})
		}
	}
}

// uploadError distinguishes a transient upload failure (network, timeout, 5xx)
// from a permanent one (4xx, malformed payload). Transient failures must stay
// queued: a venue offline for hours has to sync its backlog when it returns.
type uploadError struct {
	err       error
	retryable bool
}

func (e *uploadError) Error() string { return e.err.Error() }
func (e *uploadError) Unwrap() error { return e.err }

func isRetryable(err error) bool {
	var ue *uploadError
	if errors.As(err, &ue) {
		return ue.retryable
	}
	return true
}

// ParsedItem matches the parser's Item output (camelCase, sent to relay).
type ParsedItem struct {
	Name     string  `json:"name"`
	Quantity float64 `json:"quantity"`
	Price    float64 `json:"price"`
	Total    float64 `json:"total"`
}

func (s *Syncer) uploadOne(ctx context.Context, r queue.Receipt) error {
	// Parse the structured JSON from the parser.
	var parsed format.Receipt
	if r.ParsedJSON.Valid && r.ParsedJSON.String != "" {
		if err := json.Unmarshal([]byte(r.ParsedJSON.String), &parsed); err != nil {
			s.log.Warn("syncer: failed to unmarshal parsed_json", map[string]interface{}{
				"error": err.Error(),
				"raw":   r.ParsedJSON.String,
			})
			// Continue with empty parsed data — tabeza-staff will handle review
		}
	}

	// Map items to the relay payload's {name, quantity, price, total} shape.
	items := make([]ParsedItem, 0, len(parsed.Items))
	for _, it := range parsed.Items {
		items = append(items, ParsedItem{
			Name:     it.Name,
			Quantity: it.Quantity,
			Price:    it.UnitPrice,
			Total:    it.Total,
		})
	}

	// Which parser produced this extraction. Recorded explicitly at capture time
	// rather than guessed from the confidence float, which could not tell a
	// built-in template from a cloud result.
	parserType := r.ParserSource
	if parserType == "" {
		switch {
		case r.Confidence >= 1.0:
			parserType = "template"
		case r.Confidence > 0:
			parserType = "cloud"
		default:
			parserType = "manual"
		}
	}

	parserConfidence := "low"
	switch {
	case r.Confidence >= 1.0:
		parserConfidence = "high"
	case r.Confidence >= 0.7:
		parserConfidence = "medium"
	}

	// "learning" is the honest state for a receipt we captured but could not
	// parse yet: it is queued, visible, and will be re-parsed once a template
	// exists. It is not an error.
	parsingState := "parsed"
	if r.Confidence <= 0 {
		parsingState = "learning"
	}

	// Idempotency key: hash of bar + format + raw content. Byte-identical
	// receipts collapse to one job; distinct receipts always differ.
	idempotencyKey := sha256Hash(r.BarID + "|" + r.FormatKey + "|" + r.RawText)

	// Build payload matching tabeza-staff POST /api/printer/relay PrintJobPayload interface
	payload := map[string]interface{}{
		"barId":     r.BarID,
		"driverId":  s.deviceID,
		"timestamp": r.CapturedAt.Format(time.RFC3339),

		// Structured parsed data — Docket extracts locally and sends JSON
		"parsedData": map[string]interface{}{
			"items":         items,
			"subtotal":      parsed.Subtotal,
			"total":         parsed.Total,
			"receiptNumber": parsed.ReceiptNumber,
			"date":          parsed.Date,
			"rawText":       r.RawText,
			"confidence":    parserConfidence,
			"parsingState":  parsingState,
		},

		// Full raw text for debugging / re-parse
		"rawText":      r.RawText,
		"printerName":  "Docket Interceptor",
		"documentName": parsed.ReceiptNumber,

		"metadata": map[string]interface{}{
			// "fast" stays the wire value: existing rows and installed relays use
			// it, and tabeza-staff accepts it. The product is Docket.
			"source":             "fast",
			"product":            "docket",
			"jobId":              idempotencyKey,
			"parsing_confidence": parserConfidence,
			"parsing_method":     parserType,
			"parsing_state":      parsingState,
			"parser_confidence":  r.Confidence,
			"device_id":          s.deviceID,
			"format_key":         r.FormatKey,
		},
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return &uploadError{err: fmt.Errorf("marshal payload: %w", err), retryable: false}
	}

	req, err := http.NewRequestWithContext(ctx, "POST", s.endpoint, bytes.NewReader(body))
	if err != nil {
		return &uploadError{err: err, retryable: false}
	}
	req.Header.Set("Content-Type", "application/json")
	if s.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+s.apiKey)
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return &uploadError{err: err, retryable: true}
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK, http.StatusCreated:
		return nil
	case http.StatusRequestTimeout, http.StatusTooEarly, http.StatusTooManyRequests:
		return &uploadError{err: fmt.Errorf("server returned %d", resp.StatusCode), retryable: true}
	default:
		return &uploadError{
			err:       fmt.Errorf("server returned %d", resp.StatusCode),
			retryable: resp.StatusCode >= 500,
		}
	}
}

// Stop halts the sync loop.
func (s *Syncer) Stop() {
	close(s.stop)
}

// SetFormatKey records the most recently captured format so heartbeats can
// report which POS format this device is currently on.
func (s *Syncer) SetFormatKey(k string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.formatKey = k
}

func (s *Syncer) currentFormatKey() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.formatKey
}

func sha256Hash(input string) string {
	h := sha256.New()
	h.Write([]byte(input))
	return hex.EncodeToString(h.Sum(nil))[:32]
}
