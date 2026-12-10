package interceptor

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

// Handler is called with captured print job bytes at end-of-job.
type Handler func(data []byte)

// TCPInterceptor tees TCP streams from POS to printer.
//
// An empty printerAddr selects capture-only mode: bytes are recorded and handed
// to the handler, nothing is forwarded. That is the store-gateway shape, where
// one process listens for many tills and each till prints to its own printer.
type TCPInterceptor struct {
	listenAddr  string
	printerAddr string
	handler     Handler
	listener    net.Listener
	wg          sync.WaitGroup
	ctx         context.Context
	cancel      context.CancelFunc
}

// NewTCP creates a TCP interceptor.
func NewTCP(listenAddr, printerAddr string, handler Handler) *TCPInterceptor {
	ctx, cancel := context.WithCancel(context.Background())
	return &TCPInterceptor{
		listenAddr:  listenAddr,
		printerAddr: printerAddr,
		handler:     handler,
		ctx:         ctx,
		cancel:      cancel,
	}
}

// Start begins listening for POS connections.
func (i *TCPInterceptor) Start() error {
	ln, err := net.Listen("tcp", i.listenAddr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", i.listenAddr, err)
	}
	i.listener = ln
	go i.acceptLoop()
	return nil
}

func (i *TCPInterceptor) acceptLoop() {
	for {
		conn, err := i.listener.Accept()
		if err != nil {
			select {
			case <-i.ctx.Done():
				return
			default:
				time.Sleep(100 * time.Millisecond)
				continue
			}
		}
		i.wg.Add(1)
		go i.handleConn(conn)
	}
}

func (i *TCPInterceptor) handleConn(posConn net.Conn) {
	defer i.wg.Done()
	defer posConn.Close()

	// Capture-only mode (store gateway): an empty printer address means the till
	// sends a copy of the job and nothing is forwarded. This is how one container
	// serves many tills in a supermarket, where each till keeps its own printer.
	if i.printerAddr == "" {
		var captured bytes.Buffer
		io.Copy(&captured, posConn)
		if i.handler != nil && captured.Len() > 0 {
			i.handler(captured.Bytes())
		}
		return
	}

	printerConn, err := net.DialTimeout("tcp", i.printerAddr, 5*time.Second)
	if err != nil {
		// The printer is unreachable, so this job cannot print — but the venue
		// should still see the receipt in Tabeza. Drain and capture it so the
		// data survives; staff can switch the POS to its fallback printer entry.
		var captured bytes.Buffer
		io.Copy(&captured, posConn)
		if i.handler != nil && captured.Len() > 0 {
			i.handler(captured.Bytes())
		}
		return
	}
	defer printerConn.Close()

	var captured bytes.Buffer
	tee := io.TeeReader(posConn, &captured)

	// POS -> printer is one-way: the POS sends a print job and the printer only
	// receives (it does not send data back). A job is complete when the POS
	// stops sending (EOF on the tee). We must not wait on the reverse direction,
	// or a live printer that never writes back will hang the capture forever.
	done := make(chan struct{})
	go func() {
		defer close(done)
		io.Copy(printerConn, tee)
		// Half-close our write side so the printer flushes the job.
		if tc, ok := printerConn.(*net.TCPConn); ok {
			tc.CloseWrite()
		}
	}()

	// Mirror any printer->POS bytes (status/ack) best-effort; never block on it.
	mirrorDone := make(chan struct{})
	go func() {
		defer close(mirrorDone)
		io.Copy(posConn, printerConn)
	}()

	<-done

	// A loopback printer address is not a printer: it is a local bridge that
	// rasterises the job and then submits it to CUPS. Closing the connection
	// here kills that process before it can print. Wait for the bridge to close
	// its side (bounded, so a hung bridge cannot pin the connection forever).
	// A LAN/USB printer address keeps the old behaviour: EOF on the POS side is
	// the end of the job and the printer never needs time to reply.
	if isLoopbackAddr(i.printerAddr) {
		select {
		case <-mirrorDone:
		case <-time.After(30 * time.Second):
		}
	}

	if i.handler != nil && captured.Len() > 0 {
		i.handler(captured.Bytes())
	}
}

// isLoopbackAddr reports whether host:port points at this machine. A loopback
// printer address is a local print bridge (CUPS), not a network printer.
func isLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Stop shuts down the interceptor gracefully.
func (i *TCPInterceptor) Stop() error {
	i.cancel()
	if i.listener != nil {
		i.listener.Close()
	}
	done := make(chan struct{})
	go func() {
		i.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-time.After(10 * time.Second):
		return fmt.Errorf("shutdown timeout")
	}
}
