package interceptor

import (
	"bytes"
	"fmt"
	"os"
	"sync"
	"time"
)

// USBInterceptor reads from a USB printer device and optionally forwards to another device.
type USBInterceptor struct {
	devicePath   string
	forwardPath  string
	handler      Handler
	wg           sync.WaitGroup
	stopCh       chan struct{}
}

// NewUSB creates a USB interceptor.
func NewUSB(devicePath, forwardPath string, handler Handler) (*USBInterceptor, error) {
	if devicePath == "" {
		return nil, fmt.Errorf("usb_device path is required")
	}
	return &USBInterceptor{
		devicePath:  devicePath,
		forwardPath: forwardPath,
		handler:     handler,
		stopCh:      make(chan struct{}),
	}, nil
}

// Start opens the USB device and begins reading.
func (u *USBInterceptor) Start() error {
	u.wg.Add(1)
	go u.readLoop()
	return nil
}

func (u *USBInterceptor) readLoop() {
	defer u.wg.Done()

	for {
		select {
		case <-u.stopCh:
			return
		default:
		}

		// Open USB device for reading
		f, err := os.OpenFile(u.devicePath, os.O_RDONLY, 0)
		if err != nil {
			// Device may not be ready yet; retry
			time.Sleep(2 * time.Second)
			continue
		}

		// Read in chunks (print jobs are typically short bursts)
		var buf bytes.Buffer
		chunk := make([]byte, 4096)
		timeout := time.NewTimer(500 * time.Millisecond)
		active := true

		for active {
			select {
			case <-u.stopCh:
				f.Close()
				return
			case <-timeout.C:
				// End of job burst
				active = false
			default:
				f.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
				n, err := f.Read(chunk)
				if err != nil {
					if os.IsTimeout(err) {
						// No more data right now
						if buf.Len() > 0 {
							active = false
							break
						}
						continue
					}
					// Real error (disconnected, etc.)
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

		if buf.Len() > 0 {
			data := buf.Bytes()

			// Forward to real printer if configured
			if u.forwardPath != "" {
				go u.forward(data)
			}

			if u.handler != nil {
				u.handler(data)
			}
		}

		// Brief pause before next read attempt
		time.Sleep(100 * time.Millisecond)
	}
}

func (u *USBInterceptor) forward(data []byte) {
	f, err := os.OpenFile(u.forwardPath, os.O_WRONLY, 0)
	if err != nil {
		return
	}
	defer f.Close()
	f.Write(data)
}

// Stop halts the USB reader.
func (u *USBInterceptor) Stop() error {
	close(u.stopCh)
	done := make(chan struct{})
	go func() {
		u.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-time.After(5 * time.Second):
		return fmt.Errorf("usb shutdown timeout")
	}
}
