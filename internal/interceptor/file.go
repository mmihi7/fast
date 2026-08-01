package interceptor

import (
	"fmt"
	"os"
	"sync"
	"time"
)

// FileInterceptor reads receipt data from a file (for testing).
type FileInterceptor struct {
	path    string
	handler Handler
	wg      sync.WaitGroup
	stopCh  chan struct{}
}

// NewFile creates a file interceptor.
func NewFile(path string, handler Handler) *FileInterceptor {
	return &FileInterceptor{
		path:    path,
		handler: handler,
		stopCh:  make(chan struct{}),
	}
}

// Start watches the file for new data.
func (f *FileInterceptor) Start() error {
	f.wg.Add(1)
	go f.watchLoop()
	return nil
}

func (f *FileInterceptor) watchLoop() {
	defer f.wg.Done()

	// If file exists at start, process it once
	if info, err := os.Stat(f.path); err == nil && info.Size() > 0 {
		f.processFile()
	}

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	var lastSize int64
	for {
		select {
		case <-f.stopCh:
			return
		case <-ticker.C:
			info, err := os.Stat(f.path)
			if err != nil {
				continue
			}
			if info.Size() > lastSize {
				f.processFile()
				lastSize = info.Size()
			}
		}
	}
}

func (f *FileInterceptor) processFile() {
	data, err := os.ReadFile(f.path)
	if err != nil {
		return
	}
	if len(data) == 0 {
		return
	}
	if f.handler != nil {
		f.handler(data)
	}
}

// Stop halts the file watcher.
func (f *FileInterceptor) Stop() error {
	close(f.stopCh)
	done := make(chan struct{})
	go func() {
		f.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-time.After(5 * time.Second):
		return fmt.Errorf("file watcher shutdown timeout")
	}
}
