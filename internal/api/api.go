package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/tabeza/fast/internal/config"
	"github.com/tabeza/fast/internal/logger"
	"github.com/tabeza/fast/internal/queue"
)

// Server provides the local admin HTTP API.
type Server struct {
	addr        string
	cfg         *config.Config
	q           *queue.Queue
	log         *logger.Logger
	http        *http.Server
	pairingCode string
	paired      bool
	stopping    atomic.Bool
}

// New creates an API server.
func New(addr string, cfg *config.Config, q *queue.Queue, log *logger.Logger) *Server {
	s := &Server{
		addr: addr,
		cfg:  cfg,
		q:    q,
		log:  log,
	}
	mux := http.NewServeMux()
	// /healthz and /readyz are the container probes; /health is the original
	// endpoint and stays for the installers and GUI.
	mux.HandleFunc("/health", s.handleHealth)
	mux.HandleFunc("/healthz", s.handleHealth)
	mux.HandleFunc("/readyz", s.handleReady)
	mux.HandleFunc("/status", s.auth(s.handleStatus))
	mux.HandleFunc("/config", s.auth(s.handleConfig))
	mux.HandleFunc("/logs", s.auth(s.handleLogs))
	mux.HandleFunc("/pair", s.handlePair)

	s.http = &http.Server{
		Addr:         addr,
		Handler:      mux,
		ReadTimeout:  5 * time.Second,
		WriteTimeout: 10 * time.Second,
	}
	return s
}

// SetPairingCode enables LAN access with the given code.
func (s *Server) SetPairingCode(code string) {
	s.pairingCode = code
}

// SetStopping marks the process as shutting down so /readyz reports not-ready
// before the listener closes.
func (s *Server) SetStopping(v bool) {
	s.stopping.Store(v)
}

func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.isLocalhost(r) {
			next(w, r)
			return
		}
		if !s.paired {
			http.Error(w, `{"error":"not paired"}`, http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

func (s *Server) isLocalhost(r *http.Request) bool {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	return host == "127.0.0.1" || host == "::1"
}

// handleHealth is liveness: the process is up and serving.
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]string{"status": "ok", "product": "docket"})
}

// handleReady is readiness: the agent can accept and store work. A stopping
// process reports 503 so load balancers and supervisors drain it.
func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	if s.stopping.Load() {
		http.Error(w, `{"status":"stopping"}`, http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if _, err := s.q.Stats(ctx); err != nil {
		http.Error(w, fmt.Sprintf(`{"status":"not_ready","error":%q}`, err.Error()), http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, map[string]string{"status": "ready"})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	stats, err := s.q.Stats(ctx)
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"%s"}`, err.Error()), http.StatusInternalServerError)
		return
	}

	learning, err := s.q.LearningCount(ctx)
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"%s"}`, err.Error()), http.StatusInternalServerError)
		return
	}

	formats, err := s.q.FormatKeys(ctx, 5)
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"%s"}`, err.Error()), http.StatusInternalServerError)
		return
	}

	rawRetained, err := s.q.RawRetainedCount(ctx)
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"%s"}`, err.Error()), http.StatusInternalServerError)
		return
	}

	c := s.cfg.Get()
	writeJSON(w, map[string]interface{}{
		"product":        "docket",
		"queue_stats":    stats,
		"learning_count": learning,
		"raw_retained":   rawRetained,
		"enrolment":      c.Enrolment,
		"formats":        formats,
		"config": map[string]string{
			"bar_id":  c.BarID,
			"listen":  c.ListenAddr,
			"printer": c.PrinterAddr,
			"cloud":   c.CloudEndpoint,
			"db_path": c.DBPath,
		},
	})
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		c := s.cfg.Get()
		writeJSON(w, map[string]interface{}{
			"bar_id":         c.BarID,
			"listen_addr":    c.ListenAddr,
			"printer_addr":   c.PrinterAddr,
			"capture_mode":   string(c.CaptureMode),
			"cloud_endpoint": c.CloudEndpoint,
			"cups_queue":     c.CUPSQueue,
			"printer_type":   c.PrinterType,
			"enrolment":      c.Enrolment,
			"db_path":        c.DBPath,
		})
	case http.MethodPost:
		var updates map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&updates); err != nil {
			http.Error(w, `{"error":"invalid json"}`, http.StatusBadRequest)
			return
		}
		if err := s.cfg.Update(func(c *config.Config) {
			if v, ok := updates["bar_id"].(string); ok {
				c.BarID = v
			}
			if v, ok := updates["printer_addr"].(string); ok {
				c.PrinterAddr = v
			}
			if v, ok := updates["cloud_endpoint"].(string); ok {
				c.CloudEndpoint = v
			}
			// The real printer queue behind a local CUPS bridge. Without this,
			// printer-check may inspect the capture queue and report "ready"
			// while the physical printer is unplugged.
			if v, ok := updates["cups_queue"].(string); ok {
				c.CUPSQueue = strings.TrimSpace(v)
			}
			// Allow an operator (or an installer) to reset learning after a POS
			// swap, without hand-editing config.json.
			if v, ok := updates["enrolment_state"].(string); ok {
				c.Enrolment.State = config.EnrolmentState(v)
				c.Enrolment.FormatKey = ""
				c.Enrolment.TemplateVersion = 0
			}
		}); err != nil {
			http.Error(w, fmt.Sprintf(`{"error":"%s"}`, err.Error()), http.StatusInternalServerError)
			return
		}
		writeJSON(w, map[string]string{"status": "updated"})
	default:
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]string{"note": "log streaming not yet implemented"})
}

func (s *Server) handlePair(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid json"}`, http.StatusBadRequest)
		return
	}
	if req.Code == s.pairingCode {
		s.paired = true
		writeJSON(w, map[string]string{"status": "paired"})
		return
	}
	http.Error(w, `{"error":"invalid code"}`, http.StatusUnauthorized)
}

// Start begins serving the API.
func (s *Server) Start() error {
	s.log.Info("api: starting", map[string]interface{}{"addr": s.addr})
	go func() {
		if err := s.http.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			s.log.Error("api: serve error", map[string]interface{}{"error": err.Error()})
		}
	}()
	return nil
}

// Stop shuts down the API server.
func (s *Server) Stop(ctx context.Context) error {
	s.stopping.Store(true)
	return s.http.Shutdown(ctx)
}

func writeJSON(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
