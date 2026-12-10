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

// A loopback printer address is a local CUPS bridge. Docket must keep the
// connection open until that bridge finishes printing; closing immediately
// kills the bridge before it submits the job, which is how a receipt became a
// blank page. The handler must still run, after the bridge has closed.
func TestTCPLoopbackBridgeGetsTimeToFinish(t *testing.T) {
	printer, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen fake printer: %v", err)
	}
	defer printer.Close()

	const bridgeWork = 400 * time.Millisecond
	go func() {
		conn, err := printer.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		buf := make([]byte, 4096)
		for {
			if _, err := conn.Read(buf); err != nil {
				break
			}
		}
		// Stand in for rasterising and submitting the CUPS job.
		time.Sleep(bridgeWork)
	}()

	got := make(chan []byte, 1)
	icpt := NewTCP("127.0.0.1:0", printer.Addr().String(), func(b []byte) {
		got <- b
	})
	if err := icpt.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer icpt.Stop()

	conn, err := net.Dial("tcp", icpt.listener.Addr().String())
	if err != nil {
		t.Fatalf("dial interceptor: %v", err)
	}
	start := time.Now()
	if _, err := conn.Write([]byte("receipt-body")); err != nil {
		t.Fatalf("write: %v", err)
	}
	conn.Close()

	select {
	case b := <-got:
		if string(b) != "receipt-body" {
			t.Fatalf("captured %q, want receipt-body", b)
		}
		if elapsed := time.Since(start); elapsed < bridgeWork-50*time.Millisecond {
			t.Fatalf("handler fired after %v; bridge was cut off before it could print", elapsed)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("handler was not called")
	}
}
