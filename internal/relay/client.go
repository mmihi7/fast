// Package relay is the FAST agent's client for the FAST relay service.
package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// Device is a connected customer as seen by the venue.
type Device struct {
	DeviceID string `json:"device_id"`
	Name     string `json:"name"`
}

// Event is a roster/receipt event pushed to the venue over WebSocket.
type Event struct {
	Type      string `json:"type"`
	DeviceID  string `json:"device_id"`
	Name      string `json:"name"`
	ReceiptID string `json:"receipt_id"`
}

// Client connects a FAST venue to the relay.
type Client struct {
	baseURL   string
	venueName string
	slug      string
	token     string
	joinURL   string // canonical public URL from the relay's -base-url
	http      *http.Client

	mu      sync.RWMutex
	devices map[string]Device
}

func New(baseURL, venueName string) *Client {
	return &Client{
		baseURL:   trimSlash(baseURL),
		venueName: venueName,
		http:      &http.Client{Timeout: 30 * time.Second},
		devices:   make(map[string]Device),
	}
}

// Register creates (or reuses) a venue session with the relay.
func (c *Client) Register(ctx context.Context, slugHint string) (slug, token string, err error) {
	body, _ := json.Marshal(map[string]string{"venue_name": c.venueName, "slug": slugHint})
	req, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/sessions", bytes.NewReader(body))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()

	var out struct {
		Slug    string `json:"slug"`
		Token   string `json:"token"`
		JoinURL string `json:"join_url"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", "", err
	}
	c.slug = out.Slug
	c.token = out.Token
	// The relay's canonical public URL (from -base-url) is authoritative — it is
	// what the venue QR must point at so customers can reach the relay.
	c.joinURL = out.JoinURL
	return out.Slug, out.Token, nil
}

func (c *Client) Slug() string      { return c.slug }
func (c *Client) VenueName() string { return c.venueName }

// JoinURL returns the customer-facing join link (relay canonical URL).
func (c *Client) JoinURL() string {
	if c.joinURL != "" {
		return c.joinURL
	}
	return c.baseURL + "/s/" + c.slug
}

func (c *Client) QRURL() string { return c.JoinURL() + "/qr.png" }

// Devices returns the current roster of connected customers.
func (c *Client) Devices() []Device {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]Device, 0, len(c.devices))
	for _, d := range c.devices {
		out = append(out, d)
	}
	return out
}

// SendReceipt offers a receipt to a connected device.
func (c *Client) SendReceipt(ctx context.Context, deviceID string, payload json.RawMessage) (string, bool, error) {
	body, _ := json.Marshal(map[string]any{
		"device_id": deviceID,
		"payload":   payload,
	})
	req, err := http.NewRequestWithContext(ctx, "POST",
		c.baseURL+"/sessions/"+c.slug+"/receipts", bytes.NewReader(body))
	if err != nil {
		return "", false, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return "", false, err
	}
	defer resp.Body.Close()

	var out struct {
		ID        string `json:"id"`
		Delivered bool   `json:"delivered"`
		Error     string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", false, err
	}
	if resp.StatusCode != http.StatusOK {
		return "", false, fmt.Errorf("send receipt: %s", out.Error)
	}
	return out.ID, out.Delivered, nil
}

// StartWatch connects the venue WebSocket and keeps the roster current until
// the context is cancelled. It reconnects with backoff on failure.
func (c *Client) StartWatch(ctx context.Context, onEvent func(Event)) {
	backoff := time.Second
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		if err := c.watchOnce(ctx, onEvent); err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			if backoff < 15*time.Second {
				backoff *= 2
			}
			continue
		}
		backoff = time.Second
	}
}

func (c *Client) watchOnce(ctx context.Context, onEvent func(Event)) error {
	wsURL := "ws" + c.baseURL[len("http"):] + "/ws/venue?slug=" + c.slug + "&token=" + c.token
	conn, _, err := websocket.DefaultDialer.DialContext(ctx, wsURL, nil)
	if err != nil {
		return err
	}
	defer conn.Close()

	// Seed the roster over REST, then keep it fresh from WS events.
	c.refreshRoster(ctx)

	for {
		var ev Event
		if err := conn.ReadJSON(&ev); err != nil {
			return err
		}
		switch ev.Type {
		case "device_joined":
			c.setDevice(ev.DeviceID, ev.Name)
		case "device_left":
			c.delDevice(ev.DeviceID)
		}
		if onEvent != nil {
			onEvent(ev)
		}
	}
}

func (c *Client) refreshRoster(ctx context.Context) {
	req, _ := http.NewRequestWithContext(ctx, "GET",
		c.baseURL+"/sessions/"+c.slug+"/devices", nil)
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	var out struct {
		Devices []Device `json:"devices"`
	}
	if json.NewDecoder(resp.Body).Decode(&out) == nil {
		c.mu.Lock()
		c.devices = make(map[string]Device, len(out.Devices))
		for _, d := range out.Devices {
			c.devices[d.DeviceID] = d
		}
		c.mu.Unlock()
	}
}

func (c *Client) setDevice(id, name string) {
	c.mu.Lock()
	c.devices[id] = Device{DeviceID: id, Name: name}
	c.mu.Unlock()
}

func (c *Client) delDevice(id string) {
	c.mu.Lock()
	delete(c.devices, id)
	c.mu.Unlock()
}

func trimSlash(s string) string {
	for len(s) > 0 && s[len(s)-1] == '/' {
		s = s[:len(s)-1]
	}
	return s
}
