package relayserver

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestEndToEndRelay(t *testing.T) {
	store, err := NewStore(t.TempDir() + "/relay.db")
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer store.Close()

	hub := NewHub()
	srv := NewServer(store, hub, "http://relay.test", time.Hour)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Create a venue session.
	var sess struct {
		Slug      string `json:"slug"`
		Token     string `json:"token"`
		VenueName string `json:"venue_name"`
		JoinURL   string `json:"join_url"`
	}
	doJSON(t, "POST", ts.URL+"/sessions", map[string]any{"venue_name": "Acme Bar"}, &sess)
	if sess.Slug == "" || sess.Token == "" {
		t.Fatalf("bad session: %+v", sess)
	}

	// 2. Connect a device over WebSocket.
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/device?slug=" + sess.Slug +
		"&device_id=dev-1&name=Guest"
	devConn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("device dial: %v", err)
	}
	defer devConn.Close()

	// 3. Connect a venue watcher over WebSocket.
	venueURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/venue?slug=" + sess.Slug +
		"&token=" + sess.Token
	venueConn, _, err := websocket.DefaultDialer.Dial(venueURL, nil)
	if err != nil {
		t.Fatalf("venue dial: %v", err)
	}
	defer venueConn.Close()

	// 4. The device should appear in the roster.
	time.Sleep(100 * time.Millisecond)
	var devices struct {
		Devices []Device `json:"devices"`
	}
	doJSONAuth(t, "GET", ts.URL+"/sessions/"+sess.Slug+"/devices", sess.Token, nil, &devices)
	if len(devices.Devices) != 1 || devices.Devices[0].DeviceID != "dev-1" {
		t.Fatalf("roster = %+v, want dev-1", devices.Devices)
	}

	// 5. Venue sends a receipt to the device.
	var send struct {
		ID        string `json:"id"`
		Delivered bool   `json:"delivered"`
	}
	payload := map[string]any{"venue_name": "Acme Bar", "total": 1234.5, "items": []any{}}
	doJSONAuth(t, "POST", ts.URL+"/sessions/"+sess.Slug+"/receipts", sess.Token,
		map[string]any{"device_id": "dev-1", "payload": payload}, &send)
	if !send.Delivered || send.ID == "" {
		t.Fatalf("send = %+v, want delivered", send)
	}

	// 6. The device receives the offer.
	_ = devConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	var offer Message
	if err := devConn.ReadJSON(&offer); err != nil {
		t.Fatalf("device offer read: %v", err)
	}
	if offer.Type != MsgReceiptOffer || offer.ReceiptID != send.ID {
		t.Fatalf("offer = %+v", offer)
	}

	// 7. Device accepts via REST; venue is notified.
	doJSON(t, "POST", ts.URL+"/receipts/"+send.ID+"/accept",
		map[string]any{"device_id": "dev-1"}, &map[string]any{})

	_ = venueConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	var accepted Message
	if err := venueConn.ReadJSON(&accepted); err != nil {
		t.Fatalf("venue accepted read: %v", err)
	}
	if accepted.Type != MsgReceiptAccepted || accepted.ReceiptID != send.ID {
		t.Fatalf("accepted = %+v", accepted)
	}

	// 8. Receipt status is accepted.
	var rec struct {
		Status string `json:"status"`
	}
	doJSON(t, "GET", ts.URL+"/receipts/"+send.ID, nil, &rec)
	if rec.Status != StatusAccepted {
		t.Fatalf("status = %q, want accepted", rec.Status)
	}
}

func doJSON(t *testing.T, method, url string, body any, out any) {
	t.Helper()
	doJSONAuth(t, method, url, "", body, out)
}

func doJSONAuth(t *testing.T, method, url, token string, body any, out any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req, err := http.NewRequest(method, url, &buf)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatalf("decode: %v", err)
		}
	}
}
