package interceptor

import (
	"bytes"
	"fmt"
	"os"
	"sync"
	"time"
)

// SerialInterceptor reads from a serial port.
type SerialInterceptor struct {
	port    string
	baud    int
	handler Handler
	wg      sync.WaitGroup
	stopCh  chan struct{}
}

// NewSerial creates a serial interceptor.
// Note: requires cgo or a serial library for production. This is a stub using raw file I/O.
func NewSerial(port string, baud int, handler Handler) (*SerialInterceptor, error) {
	if port == "" {
		return nil, fmt.Errorf("serial_port is required")
	}
	return &SerialInterceptor{
		port:    port,
		baud:    baud,
		handler: handler,
		stopCh:  make(chan struct{}),
	}, nil
}

// Start opens the serial device and begins reading.
func (s *SerialInterceptor) Start() error {
	s.wg.Add(1)
	go s.readLoop()
	return nil
}

func (s *SerialInterceptor) readLoop() {
	defer s.wg.Done()

	for {
		select {
		case <-s.stopCh:
			return
		default:
		}

		f, err := os.OpenFile(s.port, os.O_RDONLY, 0)
		if err != nil {
			time.Sleep(2 * time.Second)
			continue
		}

		var buf bytes.Buffer
		chunk := make([]byte, 4096)
		timeout := time.NewTimer(500 * time.Millisecond)
		active := true

		for active {
			select {
			case <-s.stopCh:
				f.Close()
				return
			case <-timeout.C:
				active = false
			default:
				f.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
				n, err := f.Read(chunk)
				if err != nil {
					if os.IsTimeout(err) {
						if buf.Len() > 0 {
							active = false
							break
						}
						continue
					}
					active = false
					break
				}
				if n > 0 {
					buf.Write(chunk[:n])
					timeout.Reset(500 * time.Millisecond)
				}
			}
		}
		timeout.Stop()
		f.Close()

		if buf.Len() > 0 && s.handler != nil {
			s.handler(buf.Bytes())
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// Stop halts the serial reader.
func (s *SerialInterceptor) Stop() error {
	close(s.stopCh)
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-time.After(5 * time.Second):
		return fmt.Errorf("serial shutdown timeout")
	}
}
