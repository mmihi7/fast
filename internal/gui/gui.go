package gui

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/tabeza/fast/internal/config"
	"github.com/tabeza/fast/internal/logger"
	"github.com/tabeza/fast/internal/queue"
)

//go:embed static/index.html
var staticFS embed.FS

// Server provides the web GUI and its API endpoints.
type Server struct {
	addr string
	cfg  *config.Config
	q    *queue.Queue
	log  *logger.Logger
	http *http.Server
}

// New creates a GUI server.
func New(addr string, cfg *config.Config, q *queue.Queue, log *logger.Logger) *Server {
	s := &Server{
		addr: addr,
		cfg:  cfg,
		q:    q,
		log:  log,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/api/status", s.handleStatus)
	mux.HandleFunc("/api/receipts", s.handleReceipts)
	mux.HandleFunc("/api/printer-check", s.handlePrinterCheck)

	s.http = &http.Server{
		Addr:         addr,
		Handler:      mux,
		ReadTimeout:  5 * time.Second,
		WriteTimeout: 10 * time.Second,
	}
	return s
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	data, err := staticFS.ReadFile("static/index.html")
	if err != nil {
		http.Error(w, "index not found", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(data)
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	stats, err := s.q.Stats(ctx)
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"%s"}`, err.Error()), http.StatusInternalServerError)
		return
	}

	writeJSON(w, map[string]interface{}{
		"queue_stats": stats,
		"config": map[string]string{
			"bar_id": s.cfg.Get().BarID,
		},
	})
}

func (s *Server) handleReceipts(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	receipts, err := s.q.All(ctx, 1000)
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"%s"}`, err.Error()), http.StatusInternalServerError)
		return
	}

	writeJSON(w, map[string]interface{}{
		"receipts": receipts,
	})
}

// handlePrinterCheck verifies the printer is actually reachable.
// Unlike /api/status (which just confirms FAST is running), this checks
// the real printer connection based on capture mode.
func (s *Server) handlePrinterCheck(w http.ResponseWriter, r *http.Request) {
	c := s.cfg.Get()
	result := map[string]interface{}{
		"fast_alive":   true,
		"capture_mode": string(c.CaptureMode),
		"printer_ok":   false,
		"detail":       "",
	}

	switch c.CaptureMode {
	case config.ModeTCP:
		// Try to dial the printer address
		conn, err := net.DialTimeout("tcp", c.PrinterAddr, 2*time.Second)
		if err != nil {
			result["detail"] = fmt.Sprintf("Cannot reach printer at %s: %v", c.PrinterAddr, err)
		} else {
			conn.Close()
			result["printer_ok"] = true
			result["detail"] = fmt.Sprintf("Printer reachable at %s", c.PrinterAddr)
		}

	case config.ModeUSB:
		if _, err := os.Stat(c.USBDevice); err != nil {
			result["detail"] = fmt.Sprintf("USB device not found: %s", c.USBDevice)
		} else {
			result["printer_ok"] = true
			result["detail"] = fmt.Sprintf("USB device present: %s", c.USBDevice)
		}

	case config.ModeSerial:
		if _, err := os.Stat(c.SerialPort); err != nil {
			result["detail"] = fmt.Sprintf("Serial port not found: %s", c.SerialPort)
		} else {
			result["printer_ok"] = true
			result["detail"] = fmt.Sprintf("Serial port present: %s", c.SerialPort)
		}

	case config.ModeFile:
		if _, err := os.Stat(c.FilePath); os.IsNotExist(err) {
			result["detail"] = fmt.Sprintf("File path configured: %s (file does not exist yet)", c.FilePath)
		} else {
			result["detail"] = fmt.Sprintf("File path configured: %s", c.FilePath)
		}
		// File mode always reports ok — it's a testing mode
		result["printer_ok"] = true
	}

	writeJSON(w, result)
}

// Start begins serving the GUI.
func (s *Server) Start() error {
	s.log.Info("gui: starting", map[string]interface{}{"addr": s.addr})
	go func() {
		if err := s.http.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			s.log.Error("gui: serve error", map[string]interface{}{"error": err.Error()})
		}
	}()
	return nil
}

// Stop shuts down the GUI server.
func (s *Server) Stop(ctx context.Context) error {
	return s.http.Shutdown(ctx)
}

func writeJSON(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
