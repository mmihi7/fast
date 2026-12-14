package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"math/rand"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/tabeza/fast/internal/api"
	"github.com/tabeza/fast/internal/cloud"
	"github.com/tabeza/fast/internal/config"
	"github.com/tabeza/fast/internal/discovery"
	"github.com/tabeza/fast/internal/format"
	"github.com/tabeza/fast/internal/gui"
	"github.com/tabeza/fast/internal/interceptor"
	"github.com/tabeza/fast/internal/logger"
	"github.com/tabeza/fast/internal/pdftext"
	"github.com/tabeza/fast/internal/queue"
	"github.com/tabeza/fast/internal/relay"
	"github.com/tabeza/fast/internal/standalone"
	"github.com/tabeza/fast/internal/syncer"
	"github.com/tabeza/fast/internal/template"
	"github.com/tabeza/fast/internal/textifier"
)

// product is the customer-facing name. The repo, module path, and the legacy
// "fast" wire identifier stay as they are; see Brand & Naming in AGENTS.md.
const product = "Docket"

var version = "dev"

func main() {
	// Subcommand: `docket enrol` learns this venue's receipt format once, at
	// install time, and stores a template profile (not model weights).
	if len(os.Args) > 1 && os.Args[1] == "enrol" {
		os.Exit(runEnrol(os.Args[2:]))
	}

	configDefault := "/etc/fast/config.json"
	if v := os.Getenv("DOCKET_CONFIG"); v != "" {
		configDefault = v
	}

	var (
		configPath  = flag.String("config", configDefault, "Path to config file (DOCKET_CONFIG)")
		adminAddr   = flag.String("admin", "127.0.0.1:8080", "Admin API bind address")
		guiAddr     = flag.String("gui", "0.0.0.0:3000", "GUI web interface bind address")
		deviceID    = flag.String("device-id", "", "Unique device identifier for this agent")
		showVer     = flag.Bool("version", false, "Show version and exit")
		healthcheck = flag.Bool("healthcheck", false, "Probe the local admin API and exit (for container health checks)")
	)
	flag.Parse()

	if *showVer {
		fmt.Println(product, version)
		os.Exit(0)
	}

	if *healthcheck {
		os.Exit(probeHealth(*adminAddr))
	}

	log, err := logger.New("", logger.InfoLevel)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to create logger: %v\n", err)
		os.Exit(1)
	}
	log.Info("docket starting", map[string]interface{}{"version": version})

	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Error("failed to load config", map[string]interface{}{"error": err.Error()})
		os.Exit(1)
	}
	if cfg.ConfigPath == "" {
		cfg.ConfigPath = *configPath
	}

	// A fresh install has no bar_id yet: the setup page runs first and writes
	// it. Capture still queues locally meanwhile, so receipts printed before
	// setup are kept. Sync and heartbeat stay off until the box has an identity.
	//
	// Note: only bar_id counts as "unconfigured". A venue that has never been
	// issued a key must keep syncing — the relay falls back to a shared env key,
	// and skipping the syncer here would silently stop capture for every
	// pre-existing install.
	unconfigured := !cfg.Standalone && cfg.BarID == ""
	if !cfg.Standalone && cfg.BarID != "" && cfg.APIKey == "" {
		log.Warn("no api_key configured for this venue — receipts will be rejected if the relay requires one", nil)
	}
	setupURL := "http://localhost:3000/setup"
	if i := strings.LastIndex(*guiAddr, ":"); i >= 0 {
		setupURL = "http://localhost" + (*guiAddr)[i:] + "/setup"
	}
	if unconfigured {
		log.Warn("not connected to a venue yet — open the setup page to connect", map[string]interface{}{
			"setup_url": setupURL,
		})
	}
	// Generate device ID if not provided
	devID := *deviceID
	if devID == "" {
		devID = generateDeviceID()
	}

	q, err := queue.New(cfg.DBPath)
	if err != nil {
		log.Error("failed to open queue", map[string]interface{}{"error": err.Error()})
		os.Exit(1)
	}
	defer q.Close()

	txt := textifier.New(cfg.PrinterCodePage, cfg.PrinterType)
	tplStore := template.NewStore(cfg.TemplateDir)

	// Online-parsing client (subscription-gated). Only constructed when enabled;
	// used to parse unknown formats and submit format samples to the library.
	var cloudClient *cloud.Client
	if !cfg.Standalone && cfg.OnlineParseEnabled {
		cloudClient = cloud.New(cfg.CloudEndpoint, cfg.APIKey, cfg.BarID)
	}

	// Template lookup is a cheap key-authenticated GET and must work even when
	// online parsing is off — it is how a learning box receives a template that
	// was promoted from its samples.
	var lookupClient *cloud.Client
	if !cfg.Standalone && cfg.APIKey != "" {
		lookupClient = cloud.New(cfg.CloudEndpoint, cfg.APIKey, cfg.BarID)
	}

	// Standalone mode: register with the relay so customers can connect and
	// receive generic receipts. No Tabeza involved.
	var standaloneMgr *standalone.Manager
	if cfg.Standalone {
		if cfg.RelayEndpoint == "" {
			log.Error("relay_endpoint is required in standalone mode")
			os.Exit(1)
		}
		relayClient := relay.New(cfg.RelayEndpoint, cfg.VenueName)
		slug, _, err := registerWithRelay(context.Background(), log, relayClient, cfg.VenueSlug)
		if err != nil {
			log.Error("failed to register with relay", map[string]interface{}{"error": err.Error()})
			os.Exit(1)
		}
		log.Info("standalone session registered", map[string]interface{}{
			"slug": slug,
			"url":  relayClient.JoinURL(),
		})
		standaloneMgr = standalone.New(relayClient, q, log)
		go relayClient.StartWatch(context.Background(), nil)
	}

	// reportFormat is set once the syncer exists. The interceptor closure reads
	// it at capture time, so a format seen before the syncer is wired is simply
	// not reported (and the enrolled format is seeded below anyway).
	var reportFormat func(string)

	icpt, err := interceptor.New(
		string(cfg.CaptureMode),
		cfg.ListenAddr,
		cfg.PrinterAddr,
		cfg.USBDevice,
		cfg.USBForward,
		cfg.FilePath,
		cfg.SerialPort,
		cfg.SerialBaud,
		func(data []byte) {
			handleCapture(log, cfg, txt, q, cloudClient, tplStore, data, reportFormat)
		},
	)
	if err != nil {
		log.Error("failed to create interceptor", map[string]interface{}{"error": err.Error()})
		os.Exit(1)
	}

	if err := icpt.Start(); err != nil {
		log.Error("interceptor failed to start", map[string]interface{}{"error": err.Error()})
		os.Exit(1)
	}
	defer icpt.Stop()
	log.Info("interceptor active", map[string]interface{}{
		"mode":   cfg.CaptureMode,
		"type":   cfg.PrinterType,
		"device": deviceDesc(cfg),
	})

	if !cfg.Standalone && !unconfigured {
		sync := syncer.New(q, cfg, cfg.CloudEndpoint, cfg.APIKey, devID, cfg.BarID, version, log)
		// Seed from the persisted enrolment so the first heartbeat already tells
		// Tabeza which format this box is on; captures then keep it current.
		sync.SetFormatKey(cfg.Enrolment.FormatKey)
		reportFormat = sync.SetFormatKey
		sync.Start()
		defer sync.Stop()

		// Start heartbeat runner for remote dashboard fallback (every 60s)
		go sync.HeartbeatRunner(60 * time.Second)
	}

	// Retry receipts captured before this venue had a working parse path. This is
	// what drains the visible "learning" backlog once a template exists.
	appCtx, stopReparse := context.WithCancel(context.Background())
	defer stopReparse()
	go reparseLoop(appCtx, log, cfg, q, cloudClient, lookupClient, tplStore)

	// Retained print jobs expire: they contain customer data. The textified
	// receipt stays; only the original bytes go.
	go pruneRawLoop(appCtx, log, cfg, q)

	admin := api.New(*adminAddr, cfg, q, log)
	pairingCode := generatePairingCode()
	admin.SetPairingCode(pairingCode)
	log.Info("pairing code generated", map[string]interface{}{"code": pairingCode})

	if err := admin.Start(); err != nil {
		log.Error("admin api failed to start", map[string]interface{}{"error": err.Error()})
		os.Exit(1)
	}
	defer admin.Stop(context.Background())

	guiServer := gui.New(*guiAddr, cfg, q, log, standaloneMgr)
	if err := guiServer.Start(); err != nil {
		log.Error("gui failed to start", map[string]interface{}{"error": err.Error()})
		os.Exit(1)
	}
	defer guiServer.Stop(context.Background())
	log.Info("gui ready", map[string]interface{}{"addr": *guiAddr})

	if unconfigured {
		go openBrowser(setupURL)
	}

	mdnsName := "docket-standalone"
	if !cfg.Standalone {
		mdnsName = "docket-" + cfg.BarID
	}
	mdns, err := discovery.New(mdnsName, 3000)
	if err != nil {
		log.Warn("mdns discovery failed", map[string]interface{}{"error": err.Error()})
	} else {
		defer mdns.Shutdown()
		log.Info("mdns discovery active", map[string]interface{}{"service": "_docket._tcp"})
	}

	learning, _ := q.LearningCount(context.Background())
	log.Info("docket ready", map[string]interface{}{
		"capture_mode":   string(cfg.CaptureMode),
		"printer_type":   cfg.PrinterType,
		"device_id":      devID,
		"enrolment":      string(cfg.Enrolment.State),
		"template_dir":   cfg.TemplateDir,
		"format_key":     cfg.Enrolment.FormatKey,
		"learning_count": learning,
		"online_parse":   cfg.OnlineParseEnabled,
		"standalone":     cfg.Standalone,
		"db_path":        cfg.DBPath,
	})

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	// Container-friendly shutdown: stop accepting work, give in-flight requests
	// a bounded window, then let the deferred closers drain in reverse order.
	log.Info("shutting down")
	admin.SetStopping(true)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = admin.Stop(shutdownCtx)
	_ = guiServer.Stop(shutdownCtx)
	if err := q.Close(); err != nil {
		log.Warn("queue close", map[string]interface{}{"error": err.Error()})
	}
}

// probeHealth is the container health check. Distroless images have no shell or
// curl, so the binary probes itself.
func probeHealth(addr string) int {
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + addr + "/healthz")
	if err != nil {
		fmt.Fprintf(os.Stderr, "healthcheck: %v\n", err)
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintf(os.Stderr, "healthcheck: status %d\n", resp.StatusCode)
		return 1
	}
	return 0
}

// handleCapture runs the parse pipeline for one captured print job:
// textify → detect format → parse locally → (unknown?) online parse + submit sample.
func handleCapture(log *logger.Logger, cfg *config.Config, txt *textifier.Textifier, q *queue.Queue, cloudClient *cloud.Client, tplStore *template.Store, data []byte, reportFormat func(string)) {
	log.Debug("interceptor: job captured", map[string]interface{}{"bytes": len(data)})

	var text string
	var err error
	// A PDF print job (browser print, print-to-PDF POS) arrives as compressed
	// PDF bytes. Extract its text so it goes through the same receipt pipeline
	// as a plain-text job instead of becoming unparseable latin1 noise.
	if bytes.HasPrefix(data, []byte("%PDF-")) {
		if extracted, perr := pdftext.Extract(data); perr == nil && strings.TrimSpace(extracted) != "" {
			text = extracted
			log.Info("capture: pdf text extracted", map[string]interface{}{"bytes": len(data), "chars": len(text)})
		} else if perr != nil {
			log.Warn("capture: pdf text extraction failed", map[string]interface{}{"error": perr.Error()})
		}
	}
	if strings.TrimSpace(text) == "" {
		text, err = txt.Convert(data)
		if err != nil {
			log.Warn("textifier failed", map[string]interface{}{"error": err.Error()})
			text = fmt.Sprintf("[RAW:%x]", data)
		}
	}

	shape := format.Detect(text)
	key := shape.Key()

	// Report the format before parsing: heartbeat consumers need to know what
	// this box is seeing even when the receipt is still in the "learning" state.
	if reportFormat != nil && key != "" {
		reportFormat(key)
	}

	// Textification produced nothing usable (a rasterised job, or a stream in an
	// encoding we cannot read). Keep the original bytes and mark it learning:
	// this is exactly the receipt a vision model can still rescue later.
	if strings.TrimSpace(text) == "" {
		id := enqueueReceipt(log, q, cfg.BarID, text, "", 0, key, "manual", true)
		attachRaw(log, cfg, q, id, data)
		markEnrolment(log, cfg, config.StateLearning, key, 0)
		log.Info("capture produced no text", map[string]interface{}{"format_key": key, "id": id})
		return
	}

	// Local deterministic parse (the built-in template engine). A parse needs
	// BOTH line items and a total: a stray line matched as an "item" with no
	// total is not a parse, and accepting it would mark the venue as enrolled
	// and hide the receipt from the learning loop.
	rec, _ := format.Extract(text)
	if len(rec.Items) > 0 && rec.Total > 0 {
		parsedJSONb, _ := json.Marshal(rec)
		id := enqueueReceipt(log, q, cfg.BarID, text, string(parsedJSONb), 1.0, key, "template", false)
		attachRaw(log, cfg, q, id, data)
		markEnrolment(log, cfg, config.StateEnrolled, key, 0)
		return
	}
	var totalOnly *format.Receipt
	if rec.Total > 0 {
		totalOnly = rec
	}

	// A learned template is offline and deterministic: use it before spending a
	// server call. This is the payment for the model — one generation, then free
	// parses forever.
	if tplStore != nil {
		if compiled, ok := tplStore.Load(key); ok {
			if rec, conf, ok := applyTemplate(compiled, cfg, data, text); ok {
				parsedJSONb, _ := json.Marshal(rec)
				id := enqueueReceipt(log, q, cfg.BarID, text, string(parsedJSONb), conf, key, "template", false)
				attachRaw(log, cfg, q, id, data)
				stampTemplateVersion(log, q, id, compiled.T.Version)
				markEnrolment(log, cfg, config.StateEnrolled, key, compiled.T.Version)
				return
			}
			log.Warn("template did not match receipt", map[string]interface{}{"format_key": key})
		}
	}

	// Unknown format: fall back to online parsing when enabled.
	if cloudClient != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		res, perr := cloudClient.Parse(ctx, text, key)
		cancel()
		if perr == nil && res != nil && (len(res.Items) > 0 || res.Total > 0) {
			fr := format.Receipt{
				Items:         itemsFromOnline(res.Items),
				Subtotal:      res.Subtotal,
				Total:         res.Total,
				ReceiptNumber: res.ReceiptNumber,
				Date:          res.Date,
				Shape:         shape,
			}
			parsedJSONb, _ := json.Marshal(fr)
			conf := 0.9
			if res.Source == "deterministic" {
				conf = 1.0
			}
			id := enqueueReceipt(log, q, cfg.BarID, text, string(parsedJSONb), conf, key, "cloud", false)
			attachRaw(log, cfg, q, id, data)
			markEnrolment(log, cfg, config.StateEnrolled, key, 0)

			// Submit a sample so this format can be promoted to the shared library.
			sctx, scancel := context.WithTimeout(context.Background(), 10*time.Second)
			if serr := cloudClient.SubmitSample(sctx, key, shape, fr, text, "online"); serr != nil {
				log.Warn("sample submit failed", map[string]interface{}{"error": serr.Error()})
			}
			scancel()
			return
		}
		log.Warn("online parse failed or empty", map[string]interface{}{"error": errString(perr)})
	}

	// A total with no items is still worth delivering, but only as a weak parse:
	// the venue can reconcile the amount even if it cannot see the lines.
	if totalOnly != nil {
		parsedJSONb, _ := json.Marshal(totalOnly)
		id := enqueueReceipt(log, q, cfg.BarID, text, string(parsedJSONb), 0.5, key, "heuristic", false)
		attachRaw(log, cfg, q, id, data)
		markEnrolment(log, cfg, config.StateLearning, key, 0)
		log.Info("parsed total only", map[string]interface{}{"id": id, "total": totalOnly.Total})
		return
	}

	// No parse available: queue the raw text and show the venue that Docket is
	// still learning this format. Nothing is lost and nothing is guessed — an
	// invented number in a bill is worse than an unmatched receipt.
	id := enqueueReceipt(log, q, cfg.BarID, text, "", 0, key, "manual", true)
	attachRaw(log, cfg, q, id, data)
	markEnrolment(log, cfg, config.StateLearning, key, 0)
}

// applyTemplate runs a learned template over a capture. When the template names
// a codepage different from the configured one, the retained raw bytes are
// re-decoded first: a wrong decode is garbage in, and repair rules cannot undo it.
func applyTemplate(c *template.Compiled, cfg *config.Config, raw []byte, text string) (*format.Receipt, float64, bool) {
	candidate := text
	if cp := c.T.Codepage; cp != "" && !strings.EqualFold(cp, cfg.PrinterCodePage) && len(raw) > 0 {
		alt := textifier.New(cp, cfg.PrinterType)
		if decoded, err := alt.Convert(raw); err == nil && strings.TrimSpace(decoded) != "" {
			candidate = decoded
		}
	}
	return c.Apply(candidate)
}

func stampTemplateVersion(log *logger.Logger, q *queue.Queue, id int64, version int) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := q.SetTemplateVersion(ctx, id, version); err != nil {
		log.Warn("template version stamp failed", map[string]interface{}{"id": id, "error": err.Error()})
	}
}

// markEnrolment advances the install-time learning state (unknown → learning →
// enrolled) and persists it. It only writes on a real transition.
func markEnrolment(log *logger.Logger, cfg *config.Config, state config.EnrolmentState, key string, templateVersion int) {
	cur := cfg.Get()
	if cur.Enrolment.State == state && (key == "" || cur.Enrolment.FormatKey == key) {
		return
	}
	err := cfg.Update(func(c *config.Config) {
		wasEnrolled := c.Enrolment.State == config.StateEnrolled
		c.Enrolment.State = state
		if key != "" {
			c.Enrolment.FormatKey = key
		}
		if templateVersion > 0 {
			c.Enrolment.TemplateVersion = templateVersion
		}
		if state == config.StateEnrolled && !wasEnrolled {
			c.Enrolment.LearnedAt = time.Now().UTC().Format(time.RFC3339)
		}
		if state == config.StateEnrolled {
			c.Enrolment.Samples++
		}
	})
	if err != nil {
		log.Warn("enrolment update failed", map[string]interface{}{"error": err.Error()})
		return
	}
	log.Info("enrolment state", map[string]interface{}{
		"state":      string(state),
		"format_key": key,
	})
}

func enqueueReceipt(log *logger.Logger, q *queue.Queue, barID, text, parsedJSON string, confidence float64, formatKey, source string, reparse bool) int64 {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	id, err := q.EnqueueWithSource(ctx, barID, text, parsedJSON, confidence, formatKey, source, reparse)
	cancel()
	if err != nil {
		log.Error("enqueue failed", map[string]interface{}{"error": err.Error()})
		return 0
	}
	log.Info("receipt queued", map[string]interface{}{
		"id":         id,
		"confidence": confidence,
		"format_key": formatKey,
		"source":     source,
		"reparse":    reparse,
	})
	return id
}

func itemsFromOnline(items []map[string]interface{}) []format.Item {
	out := make([]format.Item, 0, len(items))
	for _, m := range items {
		name, _ := m["name"].(string)
		qty, _ := m["quantity"].(float64)
		unit, _ := m["unitPrice"].(float64)
		total, _ := m["total"].(float64)
		if unit == 0 {
			unit, _ = m["price"].(float64)
		}
		out = append(out, format.Item{Name: name, Quantity: qty, UnitPrice: unit, Total: total})
	}
	return out
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// registerWithRelay retries session registration for up to ~60s so an agent
// that boots before the relay is reachable (or during a brief outage) doesn't
// exit — it recovers on its own.
func registerWithRelay(ctx context.Context, log *logger.Logger, client *relay.Client, slugHint string) (string, string, error) {
	var lastErr error
	for attempt := 0; attempt < 30; attempt++ {
		slug, token, err := client.Register(ctx, slugHint)
		if err == nil {
			return slug, token, nil
		}
		lastErr = err
		log.Warn("relay register failed, retrying", map[string]interface{}{"error": err.Error(), "attempt": attempt + 1})
		select {
		case <-ctx.Done():
			return "", "", ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return "", "", lastErr
}

func generatePairingCode() string {
	const digits = "0123456789"
	b := make([]byte, 6)
	for i := range b {
		b[i] = digits[rand.Intn(len(digits))]
	}
	return string(b)
}

// generateDeviceID returns a stable identity for this machine. It must not
// change across restarts: printer_drivers is keyed on (bar_id, driver_id), so a
// random suffix would register a new device row every time the service starts.
// Use -device-id to run more than one agent on the same host.
func generateDeviceID() string {
	host, _ := os.Hostname()
	if host == "" {
		host = "docket-box"
	}
	return host
}

func deviceDesc(cfg *config.Config) string {
	switch cfg.CaptureMode {
	case config.ModeTCP:
		return cfg.ListenAddr + " -> " + cfg.PrinterAddr
	case config.ModeUSB:
		return cfg.USBDevice
	case config.ModeFile:
		return cfg.FilePath
	case config.ModeSerial:
		return cfg.SerialPort
	default:
		return "unknown"
	}
}

// openBrowser makes the first-run setup page reachable without a terminal.
// Failures are ignored — a headless box simply keeps the logged URL.
func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err == nil {
		_ = cmd.Process.Release()
	}
}
