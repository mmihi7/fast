package main

import (
	"context"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/tabeza/fast/internal/api"
	"github.com/tabeza/fast/internal/config"
	"github.com/tabeza/fast/internal/discovery"
	"github.com/tabeza/fast/internal/gui"
	"github.com/tabeza/fast/internal/interceptor"
	"github.com/tabeza/fast/internal/logger"
	"github.com/tabeza/fast/internal/parser"
	"github.com/tabeza/fast/internal/queue"
	"github.com/tabeza/fast/internal/syncer"
	"github.com/tabeza/fast/internal/textifier"
)

var version = "dev"

func main() {
	var (
		configPath = flag.String("config", "/etc/fast/config.json", "Path to config file")
		adminAddr  = flag.String("admin", "127.0.0.1:8080", "Admin API bind address")
		guiAddr    = flag.String("gui", "0.0.0.0:3000", "GUI web interface bind address")
		deviceID   = flag.String("device-id", "", "Unique device identifier for this FAST box")
		showVer    = flag.Bool("version", false, "Show version and exit")
	)
	flag.Parse()

	if *showVer {
		fmt.Println("FAST", version)
		os.Exit(0)
	}

	log, err := logger.New("", logger.InfoLevel)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to create logger: %v\n", err)
		os.Exit(1)
	}
	log.Info("fast starting", map[string]interface{}{"version": version})

	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Error("failed to load config", map[string]interface{}{"error": err.Error()})
		os.Exit(1)
	}
	if cfg.ConfigPath == "" {
		cfg.ConfigPath = *configPath
	}

	if cfg.BarID == "" {
		log.Error("bar_id is required")
		os.Exit(1)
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
	par := parser.New()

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
			log.Debug("interceptor: job captured", map[string]interface{}{"bytes": len(data)})

			text, err := txt.Convert(data)
			if err != nil {
				log.Warn("textifier failed", map[string]interface{}{"error": err.Error()})
				text = fmt.Sprintf("[RAW:%x]", data)
			}

			parsedJSON, confidence, err := par.Parse(text)
			if err != nil {
				log.Warn("parser failed", map[string]interface{}{"error": err.Error()})
				parsedJSON = ""
				confidence = 0
			}

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			id, err := q.Enqueue(ctx, cfg.BarID, text, parsedJSON, confidence)
			cancel()
			if err != nil {
				log.Error("enqueue failed", map[string]interface{}{"error": err.Error()})
				return
			}
			log.Info("receipt queued", map[string]interface{}{
				"id":         id,
				"confidence": confidence,
				"mode":       cfg.CaptureMode,
			})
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
		"mode":    cfg.CaptureMode,
		"type":    cfg.PrinterType,
		"device":  deviceDesc(cfg),
	})

	sync := syncer.New(q, cfg.CloudEndpoint, devID, cfg.BarID, version, log)
	sync.Start()
	defer sync.Stop()

	// Start heartbeat runner for remote dashboard fallback (every 60s)
	go sync.HeartbeatRunner(60 * time.Second)

	admin := api.New(*adminAddr, cfg, q, log)
	pairingCode := generatePairingCode()
	admin.SetPairingCode(pairingCode)
	log.Info("pairing code generated", map[string]interface{}{"code": pairingCode})

	if err := admin.Start(); err != nil {
		log.Error("admin api failed to start", map[string]interface{}{"error": err.Error()})
		os.Exit(1)
	}
	defer admin.Stop(context.Background())

	guiServer := gui.New(*guiAddr, cfg, q, log)
	if err := guiServer.Start(); err != nil {
		log.Error("gui failed to start", map[string]interface{}{"error": err.Error()})
		os.Exit(1)
	}
	defer guiServer.Stop(context.Background())
	log.Info("gui ready", map[string]interface{}{"addr": *guiAddr})

	mdns, err := discovery.New("fast-"+cfg.BarID, 3000)
	if err != nil {
		log.Warn("mdns discovery failed", map[string]interface{}{"error": err.Error()})
	} else {
		defer mdns.Shutdown()
		log.Info("mdns discovery active", map[string]interface{}{"service": "_fast._tcp"})
	}

	log.Info("fast ready", map[string]interface{}{
		"capture_mode": string(cfg.CaptureMode),
		"printer_type": cfg.PrinterType,
		"device_id":    devID,
		"ollama":       cfg.OllamaEndpoint,
	})

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	log.Info("shutting down")
}

func generatePairingCode() string {
	const digits = "0123456789"
	b := make([]byte, 6)
	for i := range b {
		b[i] = digits[rand.Intn(len(digits))]
	}
	return string(b)
}

func generateDeviceID() string {
	host, _ := os.Hostname()
	if host == "" {
		host = "fast-box"
	}
	return fmt.Sprintf("%s-%d", host, rand.Intn(10000))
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
