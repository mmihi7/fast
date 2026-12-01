package relayserver

import (
	"encoding/json"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// WS message types.
const (
	MsgDeviceJoined    = "device_joined"    // relay -> venue
	MsgDeviceLeft      = "device_left"      // relay -> venue
	MsgReceiptOffer    = "receipt_offer"    // relay -> device
	MsgReceiptAccepted = "receipt_accepted" // relay -> venue
	MsgReceiptDeclined = "receipt_declined" // relay -> venue
	MsgPing            = "ping"
)

// Message is the wire envelope for every WebSocket frame.
type Message struct {
	Type        string          `json:"type"`
	DeviceID    string          `json:"device_id,omitempty"`
	Name        string          `json:"name,omitempty"`
	ReceiptID   string          `json:"receipt_id,omitempty"`
	Payload     json.RawMessage `json:"payload,omitempty"`
	SessionSlug string          `json:"session_slug,omitempty"`
}

// Device is a connected customer as seen by the venue.
type Device struct {
	DeviceID string `json:"device_id"`
	Name     string `json:"name"`
}

// wsConn wraps a websocket connection with an outbound channel.
type wsConn struct {
	conn *websocket.Conn
	send chan []byte
}

const writeWait = 5 * time.Second

func (c *wsConn) writePump() {
	for msg := range c.send {
		c.conn.SetWriteDeadline(time.Now().Add(writeWait))
		if err := c.conn.WriteMessage(websocket.TextMessage, msg); err != nil {
			return
		}
	}
}

// Hub tracks live WebSocket connections: venue connections keyed by slug, and
// device connections keyed by device_id.
type Hub struct {
	mu      sync.Mutex
	venues  map[string]map[*wsConn]bool
	devices map[string]*deviceConn
}

type deviceConn struct {
	deviceID string
	slug     string
	name     string
	conn     *wsConn
}

func NewHub() *Hub {
	return &Hub{
		venues:  make(map[string]map[*wsConn]bool),
		devices: make(map[string]*deviceConn),
	}
}

func (h *Hub) registerVenue(slug string, conn *wsConn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.venues[slug] == nil {
		h.venues[slug] = make(map[*wsConn]bool)
	}
	h.venues[slug][conn] = true
}

func (h *Hub) unregisterVenue(slug string, conn *wsConn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.venues[slug], conn)
	if len(h.venues[slug]) == 0 {
		delete(h.venues, slug)
	}
}

// registerDevice adds a device and notifies the venue's watchers.
func (h *Hub) registerDevice(slug, deviceID, name string, conn *wsConn) {
	h.mu.Lock()
	prev := h.devices[deviceID]
	h.devices[deviceID] = &deviceConn{deviceID: deviceID, slug: slug, name: name, conn: conn}
	venueConns := h.venueConnsLocked(slug)
	h.mu.Unlock()

	// Close a prior connection for the same device_id if it exists.
	if prev != nil && prev.conn != conn {
		close(prev.conn.send)
	}

	h.broadcast(venueConns, Message{Type: MsgDeviceJoined, DeviceID: deviceID, Name: name, SessionSlug: slug})
}

func (h *Hub) unregisterDevice(deviceID string) {
	h.mu.Lock()
	d, ok := h.devices[deviceID]
	if !ok {
		h.mu.Unlock()
		return
	}
	delete(h.devices, deviceID)
	venueConns := h.venueConnsLocked(d.slug)
	h.mu.Unlock()

	h.broadcast(venueConns, Message{Type: MsgDeviceLeft, DeviceID: deviceID, Name: d.name, SessionSlug: d.slug})
}

func (h *Hub) venueConnsLocked(slug string) map[*wsConn]bool {
	out := make(map[*wsConn]bool)
	for c := range h.venues[slug] {
		out[c] = true
	}
	return out
}

// Devices returns the currently connected devices for a slug.
func (h *Hub) Devices(slug string) []Device {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := []Device{}
	for _, d := range h.devices {
		if d.slug == slug {
			out = append(out, Device{DeviceID: d.deviceID, Name: d.name})
		}
	}
	return out
}

// DeviceByID returns a connected device's info.
func (h *Hub) DeviceByID(deviceID string) (*deviceConn, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	d, ok := h.devices[deviceID]
	return d, ok
}

// offerToDevice sends a receipt offer to a specific connected device.
func (h *Hub) offerToDevice(deviceID string, msg Message) bool {
	h.mu.Lock()
	d, ok := h.devices[deviceID]
	h.mu.Unlock()
	if !ok {
		return false
	}
	return sendConn(d.conn, msg)
}

// notifyVenue broadcasts an event to a slug's venue watchers.
func (h *Hub) notifyVenue(slug string, msg Message) {
	h.mu.Lock()
	conns := h.venueConnsLocked(slug)
	h.mu.Unlock()
	h.broadcast(conns, msg)
}

func (h *Hub) broadcast(conns map[*wsConn]bool, msg Message) {
	if len(conns) == 0 {
		return
	}
	data, err := json.Marshal(msg)
	if err != nil {
		return
	}
	for c := range conns {
		select {
		case c.send <- data:
		default:
		}
	}
}

func sendConn(c *wsConn, msg Message) bool {
	data, err := json.Marshal(msg)
	if err != nil {
		return false
	}
	select {
	case c.send <- data:
		return true
	default:
		return false
	}
}
