package gui

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/tabeza/fast/internal/config"
	"github.com/tabeza/fast/internal/logger"
	"github.com/tabeza/fast/internal/printercheck"
	"github.com/tabeza/fast/internal/queue"
	"github.com/tabeza/fast/internal/standalone"
)

//go:embed static/index.html
//go:embed static/standalone.html
//go:embed static/setup.html
var staticFS embed.FS

// Server provides the web GUI and its API endpoints.
type Server struct {
	addr       string
	cfg        *config.Config
	q          *queue.Queue
	log        *logger.Logger
	standalone *standalone.Manager
	http       *http.Server
}

// New creates a GUI server. mgr is non-nil only in standalone mode.
func New(addr string, cfg *config.Config, q *queue.Queue, log *logger.Logger, mgr *standalone.Manager) *Server {
	s := &Server{
		addr:       addr,
		cfg:        cfg,
		q:          q,
		log:        log,
		standalone: mgr,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/api/status", s.handleStatus)
	mux.HandleFunc("/api/receipts", s.handleReceipts)
	mux.HandleFunc("/api/printer-check", s.handlePrinterCheck)
	mux.HandleFunc("/setup", s.handleSetupPage)
	mux.HandleFunc("/api/setup/claim", s.handleSetupClaim)
	mux.HandleFunc("/standalone", s.handleStandalonePage)
	mux.HandleFunc("/api/standalone/state", s.handleStandaloneState)
	mux.HandleFunc("/api/standalone/send", s.handleStandaloneSend)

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

	learning, err := s.q.LearningCount(ctx)
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"%s"}`, err.Error()), http.StatusInternalServerError)
		return
	}

	cfg := s.cfg.Get()
	writeJSON(w, map[string]interface{}{
		"product":        "docket",
		"queue_stats":    stats,
		"learning_count": learning,
		"enrolment":      cfg.Enrolment,
		"config": map[string]string{
			"bar_id": cfg.BarID,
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
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	res := printercheck.Check(ctx, c)

	result := map[string]interface{}{
		"fast_alive":   true,
		"capture_mode": res.CaptureMode,
		"printer_ok":   res.OK,
		"detail":       res.Detail,
	}
	if res.Check != "" {
		result["check"] = res.Check
	}
	if res.Queue != "" {
		result["queue"] = res.Queue
	}

	writeJSON(w, result)
}

func (s *Server) handleStandalonePage(w http.ResponseWriter, r *http.Request) {
	if s.standalone == nil {
		http.NotFound(w, r)
		return
	}
	data, err := staticFS.ReadFile("static/standalone.html")
	if err != nil {
		http.Error(w, "standalone not found", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(data)
}

func (s *Server) handleStandaloneState(w http.ResponseWriter, r *http.Request) {
	if s.standalone == nil {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, map[string]interface{}{
		"slug":       s.standalone.Slug(),
		"venue_name": s.standalone.VenueName(),
		"join_url":   s.standalone.JoinURL(),
		"qr_url":     s.standalone.QRURL(),
		"devices":    s.standalone.Devices(),
	})
}

func (s *Server) handleStandaloneSend(w http.ResponseWriter, r *http.Request) {
	if s.standalone == nil {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		ReceiptID int64  `json:"receipt_id"`
		DeviceID  string `json:"device_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"invalid json"}`, http.StatusBadRequest)
		return
	}
	if body.ReceiptID == 0 || body.DeviceID == "" {
		http.Error(w, `{"error":"receipt_id and device_id required"}`, http.StatusBadRequest)
		return
	}
	if err := s.standalone.SendReceipt(r.Context(), body.ReceiptID, body.DeviceID); err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"%s"}`, err.Error()), http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]string{"status": "sent"})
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

// ── First-run setup ─────────────────────────────────────────────────────────
//
// A fresh install has no bar_id and no key. Rather than making an installer
// edit JSON, the agent serves a page where the venue's connection code is
// typed; redeeming it writes both values and the service restarts itself.

// setupClaimURL derives the claim endpoint from the configured relay endpoint,
// so a self-hosted or staging deployment claims against its own host.
func setupClaimURL(cloudEndpoint string) string {
	const relayPath = "/api/printer/relay"
	if strings.HasSuffix(cloudEndpoint, relayPath) {
		return strings.TrimSuffix(cloudEndpoint, relayPath) + "/api/docket/claim"
	}
	return "https://venue.tabeza.co.ke/api/docket/claim"
}

func writeSetupError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code, "message": message})
}

// setupIsLocalOnly keeps the first-run page off the venue LAN. Binding the GUI
// to 0.0.0.0 is intentional (installers view status from another device), but
// anything that can write bar_id and the venue key must be the box itself.
func setupIsLocalOnly(w http.ResponseWriter, r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		http.Error(w, "setup is only available on this computer", http.StatusForbidden)
		return false
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		http.Error(w, "setup is only available on this computer", http.StatusForbidden)
		return false
	}
	return true
}

func (s *Server) handleSetupPage(w http.ResponseWriter, r *http.Request) {
	if !setupIsLocalOnly(w, r) {
		return
	}
	data, err := staticFS.ReadFile("static/setup.html")
	if err != nil {
		http.Error(w, "setup page not found", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(data)
}

func (s *Server) handleSetupClaim(w http.ResponseWriter, r *http.Request) {
	if !setupIsLocalOnly(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeSetupError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST only")
		return
	}

	var req struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeSetupError(w, http.StatusBadRequest, "invalid_json", "Send {\"code\":\"...\"}")
		return
	}

	code := strings.Map(func(r rune) rune {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		return -1
	}, strings.ToUpper(strings.TrimSpace(req.Code)))

	if len(code) != 8 {
		writeSetupError(w, http.StatusBadRequest, "invalid_code", "Enter all 8 characters.")
		return
	}

	cfg := s.cfg.Get()
	payload, _ := json.Marshal(map[string]string{"code": code, "driver_id": "setup"})

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Post(setupClaimURL(cfg.CloudEndpoint), "application/json", bytes.NewReader(payload))
	if err != nil {
		s.log.Error("setup: claim request failed", map[string]interface{}{"error": err.Error()})
		writeSetupError(w, http.StatusBadGateway, "network_error",
			"Could not reach Tabeza. Check this computer's internet connection.")
		return
	}
	defer resp.Body.Close()

	var out struct {
		BarID         string `json:"bar_id"`
		APIKey        string `json:"api_key"`
		VenueName     string `json:"venue_name"`
		OnlineParsing bool   `json:"online_parsing"`
		Error         string `json:"error"`
		Message       string `json:"message"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&out)

	if resp.StatusCode != http.StatusOK || out.BarID == "" || out.APIKey == "" {
		message := out.Message
		if message == "" {
			switch out.Error {
			case "code_expired":
				message = "That code has expired — ask the venue for a new one."
			case "invalid_code":
				message = "That code is not valid. Check it and try again."
			default:
				message = "Could not connect. Try again."
			}
		}
		writeSetupError(w, http.StatusBadRequest, out.Error, message)
		return
	}

	if err := s.cfg.Update(func(c *config.Config) {
		c.BarID = out.BarID
		c.APIKey = out.APIKey
		// The venue's online-parsing entitlement travels with the claim so a
		// fresh install never starts with the flag silently off.
		c.OnlineParseEnabled = out.OnlineParsing
	}); err != nil {
		s.log.Error("setup: failed to save config", map[string]interface{}{"error": err.Error()})
		writeSetupError(w, http.StatusInternalServerError, "save_failed",
			"Connected, but could not save the configuration file.")
		return
	}

	s.log.Info("setup: venue connected", map[string]interface{}{"bar_id": out.BarID})

	writeJSON(w, map[string]string{
		"status": "connected",
		"venue":  out.VenueName,
		"bar_id": out.BarID,
	})

	// The syncer and heartbeat were constructed at startup with the previous
	// (empty) identity, so the process restarts to adopt the new one. systemd
	// and NSSM both bring it straight back.
	go func() {
		time.Sleep(1500 * time.Millisecond)
		os.Exit(0)
	}()
}
