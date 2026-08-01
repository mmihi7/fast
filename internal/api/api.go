package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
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
	mux.HandleFunc("/health", s.handleHealth)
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

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]string{"status": "ok"})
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
			"bar_id":   s.cfg.Get().BarID,
			"listen":     s.cfg.Get().ListenAddr,
			"printer":    s.cfg.Get().PrinterAddr,
			"cloud":      s.cfg.Get().CloudEndpoint,
			"ollama":     s.cfg.Get().OllamaEndpoint,
		},
	})
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		c := s.cfg.Get()
		writeJSON(w, map[string]interface{}{
			"bar_id":          c.BarID,
			"listen_addr":     c.ListenAddr,
			"printer_addr":    c.PrinterAddr,
			"capture_mode":    string(c.CaptureMode),
			"cloud_endpoint":  c.CloudEndpoint,
			"ollama_endpoint": c.OllamaEndpoint,
			"ollama_model":    c.OllamaModel,
			"db_path":         c.DBPath,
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
			if v, ok := updates["ollama_endpoint"].(string); ok {
				c.OllamaEndpoint = v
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
	return s.http.Shutdown(ctx)
}

func writeJSON(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
