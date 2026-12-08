package interceptor

import (
	"net"
	"testing"
	"time"
)

// If the printer is unreachable the job cannot print, but the receipt must
// still be captured and queued for Tabeza. Staff can fall back to a second POS
// printer entry while the printer/Docket path is fixed.
func TestTCPDialFailureStillCaptures(t *testing.T) {
	// Reserve a port, then close it, so the printer dial is guaranteed to fail.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	deadPrinter := l.Addr().String()
	l.Close()

	got := make(chan []byte, 1)
	icpt := NewTCP("127.0.0.1:0", deadPrinter, func(b []byte) {
		got <- b
	})
	if err := icpt.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer icpt.Stop()

	addr := icpt.listener.Addr().String()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial interceptor: %v", err)
	}
	if _, err := conn.Write([]byte("receipt-body")); err != nil {
		t.Fatalf("write: %v", err)
	}
	conn.Close()

	select {
	case b := <-got:
		if string(b) != "receipt-body" {
			t.Fatalf("captured %q, want receipt-body", b)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("handler was not called when the printer dial failed")
	}
}
