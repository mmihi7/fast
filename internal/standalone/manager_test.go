package standalone

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/tabeza/fast/internal/logger"
	"github.com/tabeza/fast/internal/queue"
	"github.com/tabeza/fast/internal/relay"
	"github.com/tabeza/fast/internal/relayserver"
)

func TestManagerSendReceipt(t *testing.T) {
	store, err := relayserver.NewStore(t.TempDir() + "/relay.db")
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer store.Close()
	hub := relayserver.NewHub()
	ts := httptest.NewServer(relayserver.NewServer(store, hub, "http://relay.test", time.Hour).Handler())
	defer ts.Close()

	log, _ := logger.New("", logger.ErrorLevel)

	client := relay.New(ts.URL, "Acme Bar")
	slug, _, err := client.Register(context.Background(), "")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if slug == "" {
		t.Fatal("empty slug")
	}

	// Customer connects over WebSocket.
	wsURL := "ws" + ts.URL[len("http"):] + "/ws/device?slug=" + slug + "&device_id=dev-1&name=Guest"
	devConn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("device dial: %v", err)
	}
	defer devConn.Close()

	// Venue watcher connects and keeps the roster fresh.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go client.StartWatch(ctx, nil)

	waitFor(t, 2*time.Second, func() bool { return len(client.Devices()) == 1 })

	// Queue a parsed receipt.
	q, err := queue.New(t.TempDir() + "/fast.db")
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	defer q.Close()
	parsed, _ := json.Marshal(map[string]any{
		"items":          []map[string]any{{"name": "Tusker", "quantity": 2, "unit_price": 250, "total": 500}},
		"subtotal":       500,
		"total":          500,
		"receipt_number": "RCPT-1",
		"date":           "2026-11-04",
	})
	id, err := q.Enqueue(context.Background(), "standalone", "raw", string(parsed), 1.0, "v1-x", false)
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	mgr := New(client, q, log)
	if err := mgr.SendReceipt(context.Background(), id, "dev-1"); err != nil {
		t.Fatalf("send: %v", err)
	}

	// Customer receives the offer.
	_ = devConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	var offer map[string]interface{}
	if err := devConn.ReadJSON(&offer); err != nil {
		t.Fatalf("offer read: %v", err)
	}
	if offer["type"] != "receipt_offer" {
		t.Fatalf("offer = %v", offer)
	}

	// Queue entry is marked synced.
	got, err := q.Get(context.Background(), id)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.SyncStatus != "synced" {
		t.Fatalf("status = %q, want synced", got.SyncStatus)
	}
}

func waitFor(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("condition not met within timeout")
}
