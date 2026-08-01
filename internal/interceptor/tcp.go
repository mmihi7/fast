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

	printerConn, err := net.DialTimeout("tcp", i.printerAddr, 5*time.Second)
	if err != nil {
		io.Copy(io.Discard, posConn)
		return
	}
	defer printerConn.Close()

	var captured bytes.Buffer
	tee := io.TeeReader(posConn, &captured)

	var fwdWg sync.WaitGroup
	fwdWg.Add(2)

	go func() {
		defer fwdWg.Done()
		io.Copy(printerConn, tee)
	}()

	go func() {
		defer fwdWg.Done()
		io.Copy(posConn, printerConn)
	}()

	fwdWg.Wait()

	if i.handler != nil && captured.Len() > 0 {
		i.handler(captured.Bytes())
	}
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
