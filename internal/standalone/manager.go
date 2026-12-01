// Package standalone wires the FAST agent's generic-receipt mode: capture a
// receipt, keep it in the local queue, and let the venue one-click send it to a
// connected customer via the relay.
package standalone

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/tabeza/fast/internal/format"
	"github.com/tabeza/fast/internal/logger"
	"github.com/tabeza/fast/internal/queue"
	"github.com/tabeza/fast/internal/relay"
)

// Manager holds the relay connection and local queue for standalone mode.
type Manager struct {
	Relay *relay.Client
	q     *queue.Queue
	log   *logger.Logger
}

func New(relayClient *relay.Client, q *queue.Queue, log *logger.Logger) *Manager {
	return &Manager{Relay: relayClient, q: q, log: log}
}

// Devices returns the connected-customer roster.
func (m *Manager) Devices() []relay.Device { return m.Relay.Devices() }

func (m *Manager) Slug() string      { return m.Relay.Slug() }
func (m *Manager) JoinURL() string   { return m.Relay.JoinURL() }
func (m *Manager) QRURL() string     { return m.Relay.QRURL() }
func (m *Manager) VenueName() string { return m.Relay.VenueName() }

// SendReceipt builds a clean receipt payload for the queued receipt and offers
// it to the given device over the relay.
func (m *Manager) SendReceipt(ctx context.Context, receiptID int64, deviceID string) error {
	r, err := m.q.Get(ctx, receiptID)
	if err != nil {
		return fmt.Errorf("receipt %d not found: %w", receiptID, err)
	}

	var parsed format.Receipt
	if r.ParsedJSON.Valid && r.ParsedJSON.String != "" {
		_ = json.Unmarshal([]byte(r.ParsedJSON.String), &parsed)
	}

	payload := map[string]any{
		"venue_name":     m.Relay.VenueName(),
		"items":          parsed.Items,
		"subtotal":       parsed.Subtotal,
		"total":          parsed.Total,
		"receipt_number": parsed.ReceiptNumber,
		"date":           parsed.Date,
		"captured_at":    r.CapturedAt,
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	id, delivered, err := m.Relay.SendReceipt(ctx, deviceID, raw)
	if err != nil {
		return err
	}
	if !delivered {
		return fmt.Errorf("customer is not connected")
	}

	if err := m.q.MarkSynced(ctx, r.ID); err != nil {
		m.log.Warn("standalone: mark synced", map[string]interface{}{"error": err.Error()})
	}
	m.log.Info("standalone: receipt sent", map[string]interface{}{
		"receipt_id": r.ID,
		"relay_id":   id,
		"device":     deviceID,
	})
	return nil
}
