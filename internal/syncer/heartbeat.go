package syncer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// sendHeartbeat pings tabeza-staff's heartbeat endpoint to update printer_drivers.
// This is a lightweight status update for remote dashboard fallback (when staff
// accesses the dashboard from outside the venue LAN).
func (s *Syncer) sendHeartbeat(ctx context.Context) error {
	heartbeatEndpoint := s.heartbeatEndpoint

	payload := map[string]interface{}{
		"barId":     s.barID,
		"driverId":  s.deviceID,
		"version":   s.version,
		"status":    "online",
		"formatKey": s.currentFormatKey(),
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("heartbeat marshal: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", heartbeatEndpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if s.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+s.apiKey)
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return fmt.Errorf("heartbeat returned %d", resp.StatusCode)
	}

	return nil
}

// HeartbeatRunner sends periodic heartbeats on a fixed interval.
// Runs in a separate goroutine. Heartbeat failures are logged but not retried
// aggressively — the next interval will retry naturally.
func (s *Syncer) HeartbeatRunner(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	// Send immediately on startup
	s.doSendHeartbeat()

	for {
		select {
		case <-ticker.C:
			s.doSendHeartbeat()
		case <-s.stop:
			return
		}
	}
}

func (s *Syncer) doSendHeartbeat() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := s.sendHeartbeat(ctx); err != nil {
		s.log.Warn("syncer: heartbeat failed", map[string]interface{}{
			"error": err.Error(),
		})
	}
}