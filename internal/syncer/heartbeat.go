package syncer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/tabeza/fast/internal/config"
	"github.com/tabeza/fast/internal/printercheck"
)

// sendHeartbeat pings tabeza-staff's heartbeat endpoint to update printer_drivers.
// This is a lightweight status update for remote dashboard fallback (when staff
// accesses the dashboard from outside the venue LAN).
func (s *Syncer) sendHeartbeat(ctx context.Context) error {
	heartbeatEndpoint := s.heartbeatEndpoint

	// Installed is not connected. Report what the printer is actually doing so
	// the dashboard never shows "connected" for an unplugged printer just
	// because the agent process is still running.
	status := "online"
	payload := map[string]interface{}{
		"barId":     s.barID,
		"driverId":  s.deviceID,
		"version":   s.version,
		"status":    status,
		"formatKey": s.currentFormatKey(),
	}
	if s.cfg != nil {
		health := printercheck.Check(ctx, s.cfg.Get())
		if !health.OK {
			status = "error"
		}
		payload["status"] = status
		payload["printerOk"] = health.OK
		payload["printerDetail"] = health.Detail
		payload["printerCheck"] = health.Check
		payload["printerQueue"] = health.Queue
		payload["captureMode"] = health.CaptureMode
		payload["enrolment"] = string(s.cfg.Get().Enrolment.State)
	}
	// Learning progress for the venue dashboard. `samples` counts receipts of
	// the current format toward the 5 needed to learn a layout; `learningCount`
	// is the unparsed backlog.
	if s.queue != nil {
		if n, lerr := s.queue.LearningCount(ctx); lerr == nil {
			payload["learningCount"] = n
		}
		if n, lerr := s.queue.SampleCount(ctx, s.currentFormatKey()); lerr == nil {
			payload["samples"] = n
		}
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

	// Reconcile the venue's online-parsing flag from the heartbeat response so
	// an existing install picks up a change without re-claiming.
	if s.cfg != nil {
		var hb struct {
			OnlineParsingEnabled *bool `json:"online_parsing_enabled"`
		}
		if derr := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&hb); derr == nil && hb.OnlineParsingEnabled != nil {
			if s.cfg.Get().OnlineParseEnabled != *hb.OnlineParsingEnabled {
				_ = s.cfg.Update(func(c *config.Config) {
					c.OnlineParseEnabled = *hb.OnlineParsingEnabled
				})
				s.log.Info("syncer: online_parse_enabled reconciled", map[string]interface{}{
					"online_parse_enabled": *hb.OnlineParsingEnabled,
				})
			}
		}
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
