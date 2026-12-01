package relayserver

import (
	"embed"
	"encoding/json"
	"net/http"
	"time"

	"github.com/gorilla/websocket"
	qrcode "github.com/skip2/go-qrcode"
)

//go:embed static/index.html
var staticFS embed.FS

// DefaultTTL is how long an offered receipt stays pending before expiring.
const DefaultTTL = 12 * time.Hour

// Server is the relay HTTP/WS server.
type Server struct {
	store    *Store
	hub      *Hub
	upgrader websocket.Upgrader
	baseURL  string
	ttl      time.Duration
}

func NewServer(store *Store, hub *Hub, baseURL string, ttl time.Duration) *Server {
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	return &Server{
		store:   store,
		hub:     hub,
		baseURL: baseURL,
		ttl:     ttl,
		upgrader: websocket.Upgrader{
			ReadBufferSize:  1024,
			WriteBufferSize: 1024,
			CheckOrigin:     func(*http.Request) bool { return true },
		},
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("POST /sessions", s.handleCreateSession)
	mux.HandleFunc("GET /sessions/{slug}", s.handleGetSession)
	mux.HandleFunc("GET /sessions/{slug}/devices", s.handleListDevices)
	mux.HandleFunc("POST /sessions/{slug}/receipts", s.handleSendReceipt)
	mux.HandleFunc("GET /receipts/{id}", s.handleGetReceipt)
	mux.HandleFunc("POST /receipts/{id}/accept", s.handleAccept)
	mux.HandleFunc("POST /receipts/{id}/decline", s.handleDecline)

	mux.HandleFunc("GET /ws/venue", s.handleVenueWS)
	mux.HandleFunc("GET /ws/device", s.handleDeviceWS)

	mux.HandleFunc("GET /s/{slug}/qr.png", s.handleQR)
	mux.HandleFunc("GET /s/{slug}", s.handleApp)
	mux.HandleFunc("GET /", s.handleApp)

	return mux
}

// --- REST handlers ---------------------------------------------------------

func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	var body struct {
		VenueName string `json:"venue_name"`
		Slug      string `json:"slug"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)

	sess, err := s.store.CreateSession(body.VenueName, body.Slug)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"slug":       sess.Slug,
		"token":      sess.Token,
		"venue_name": sess.VenueName,
		"join_url":   s.baseURL + "/s/" + sess.Slug,
	})
}

func (s *Server) handleGetSession(w http.ResponseWriter, r *http.Request) {
	sess, err := s.store.GetSession(r.PathValue("slug"))
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "session not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"slug": sess.Slug, "venue_name": sess.VenueName})
}

func (s *Server) handleListDevices(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if !s.authorize(r, slug) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": s.hub.Devices(slug)})
}

func (s *Server) handleSendReceipt(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if !s.authorize(r, slug) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return
	}

	var body struct {
		DeviceID string          `json:"device_id"`
		Payload  json.RawMessage `json:"payload"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	if body.DeviceID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "device_id required"})
		return
	}

	rec, err := s.store.CreateReceipt(slug, body.DeviceID, string(body.Payload), s.ttl)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	// Deliver the offer over WebSocket; if the device is offline, the receipt
	// simply stays pending until expiry.
	delivered := s.hub.offerToDevice(body.DeviceID, Message{
		Type:      MsgReceiptOffer,
		ReceiptID: rec.ID,
		Payload:   body.Payload,
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"id":        rec.ID,
		"delivered": delivered,
	})
}

func (s *Server) handleGetReceipt(w http.ResponseWriter, r *http.Request) {
	rec, err := s.store.GetReceipt(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "receipt not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":      rec.ID,
		"status":  rec.Status,
		"payload": json.RawMessage(rec.Payload),
	})
}

func (s *Server) handleAccept(w http.ResponseWriter, r *http.Request) {
	s.resolveReceipt(w, r, StatusAccepted, MsgReceiptAccepted)
}

func (s *Server) handleDecline(w http.ResponseWriter, r *http.Request) {
	s.resolveReceipt(w, r, StatusDeclined, MsgReceiptDeclined)
}

func (s *Server) resolveReceipt(w http.ResponseWriter, r *http.Request, status, msgType string) {
	rec, err := s.store.GetReceipt(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "receipt not found"})
		return
	}
	var body struct {
		DeviceID string `json:"device_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body.DeviceID != "" && body.DeviceID != rec.DeviceID {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "not your receipt"})
		return
	}
	if err := s.store.SetReceiptStatus(rec.ID, status, status == StatusAccepted); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.hub.notifyVenue(rec.Slug, Message{Type: msgType, ReceiptID: rec.ID, DeviceID: rec.DeviceID})
	writeJSON(w, http.StatusOK, map[string]any{"status": status})
}

// --- WebSocket handlers ----------------------------------------------------

func (s *Server) handleVenueWS(w http.ResponseWriter, r *http.Request) {
	slug := r.URL.Query().Get("slug")
	if !s.authorize(r, slug) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	c := &wsConn{conn: conn, send: make(chan []byte, 16)}
	s.hub.registerVenue(slug, c)
	go c.writePump()
	s.readPump(conn, func(msg Message) {
		// Venue does not send anything meaningful over WS today.
	})
	s.hub.unregisterVenue(slug, c)
	close(c.send)
}

func (s *Server) handleDeviceWS(w http.ResponseWriter, r *http.Request) {
	slug := r.URL.Query().Get("slug")
	deviceID := r.URL.Query().Get("device_id")
	name := r.URL.Query().Get("name")
	if slug == "" || deviceID == "" {
		http.Error(w, "slug and device_id required", http.StatusBadRequest)
		return
	}
	if _, err := s.store.GetSession(slug); err != nil {
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}

	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	c := &wsConn{conn: conn, send: make(chan []byte, 16)}
	s.hub.registerDevice(slug, deviceID, name, c)
	go c.writePump()
	s.readPump(conn, func(msg Message) {
		switch msg.Type {
		case MsgReceiptAccepted, MsgReceiptDeclined:
			status := StatusAccepted
			if msg.Type == MsgReceiptDeclined {
				status = StatusDeclined
			}
			if msg.ReceiptID != "" {
				_ = s.store.SetReceiptStatus(msg.ReceiptID, status, status == StatusAccepted)
				s.hub.notifyVenue(slug, Message{Type: msg.Type, ReceiptID: msg.ReceiptID, DeviceID: deviceID})
			}
		}
	})
	s.hub.unregisterDevice(deviceID)
	close(c.send)
}

// readPump forwards incoming frames to onMessage; on return the connection is
// closed by the caller.
func (s *Server) readPump(conn *websocket.Conn, onMessage func(Message)) {
	conn.SetReadLimit(1 << 20)
	conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	})
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var msg Message
		if err := json.Unmarshal(data, &msg); err == nil {
			onMessage(msg)
		}
	}
}

// --- static + QR -----------------------------------------------------------

func (s *Server) handleApp(w http.ResponseWriter, r *http.Request) {
	data, err := staticFS.ReadFile("static/index.html")
	if err != nil {
		http.Error(w, "app not found", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(data)
}

func (s *Server) handleQR(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	png, err := qrcode.Encode(s.baseURL+"/s/"+slug, qrcode.Medium, 256)
	if err != nil {
		http.Error(w, "qr failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Write(png)
}

// --- helpers ---------------------------------------------------------------

func (s *Server) authorize(r *http.Request, slug string) bool {
	sess, err := s.store.GetSession(slug)
	if err != nil {
		return false
	}
	auth := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if len(auth) > len(prefix) && auth[:len(prefix)] == prefix {
		return auth[len(prefix):] == sess.Token
	}
	return r.URL.Query().Get("token") == sess.Token
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
