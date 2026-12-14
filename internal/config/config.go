package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// CaptureMode defines how Docket captures printer data.
type CaptureMode string

const (
	ModeTCP    CaptureMode = "tcp"
	ModeUSB    CaptureMode = "usb"
	ModeFile   CaptureMode = "file"
	ModeSerial CaptureMode = "serial"
)

// EnrolmentState tracks the install-time format-learning lifecycle.
//
// unknown  — no receipt has been seen yet
// learning — receipts have been captured but no parse is available for this
//
//	format; they are queued for review, and the state is visible to staff
//
// enrolled — a template parses this venue's format; the profile is stored
type EnrolmentState string

const (
	StateUnknown  EnrolmentState = "unknown"
	StateLearning EnrolmentState = "learning"
	StateEnrolled EnrolmentState = "enrolled"
)

// Enrolment is the venue profile learned at install. It records a template
// reference and the format key — kilobytes of JSON, never model weights.
type Enrolment struct {
	State           EnrolmentState `json:"state"`
	FormatKey       string         `json:"format_key,omitempty"`
	TemplateVersion int            `json:"template_version,omitempty"`
	Samples         int            `json:"samples,omitempty"`
	LearnedAt       string         `json:"learned_at,omitempty"`
}

// Config is the single source of truth for Docket configuration.
type Config struct {
	mu sync.RWMutex

	BarID         string `json:"bar_id"`
	CloudEndpoint string `json:"cloud_endpoint"`

	// Capture mode and device settings
	CaptureMode     CaptureMode `json:"capture_mode"`
	ListenAddr      string      `json:"listen_addr"`
	PrinterAddr     string      `json:"printer_addr"`
	USBDevice       string      `json:"usb_device"`
	USBForward      string      `json:"usb_forward"`
	FilePath        string      `json:"file_path"`
	SerialPort      string      `json:"serial_port"`
	SerialBaud      int         `json:"serial_baud"`
	PrinterType     string      `json:"printer_type"`
	PrinterCodePage string      `json:"printer_code_page"`

	// CUPSQueue is the local CUPS destination behind a print bridge. When set,
	// /api/printer-check asks CUPS for the queue's state instead of dialling
	// printer_addr: the bridge socket stays open even when the printer is
	// unplugged, so a successful dial proves nothing about paper.
	CUPSQueue string `json:"cups_queue"`

	// Install-time format learning (see Enrolment).
	Enrolment Enrolment `json:"enrolment"`

	// Raw capture retention. The original print job is the only representation a
	// vision model can read later: textify is lossy and never reports failure, so
	// dropping the bytes makes a bad decode permanent.
	RetainRawBytes bool `json:"retain_raw_bytes"`
	RetainRawDays  int  `json:"retain_raw_days"`
	RetainRawMaxKB int  `json:"retain_raw_max_kb"`

	// Auth + online parsing
	APIKey             string `json:"api_key"`
	OnlineParseEnabled bool   `json:"online_parse_enabled"`

	// Standalone mode (generic receipts, no Tabeza)
	Standalone    bool   `json:"standalone"`
	RelayEndpoint string `json:"relay_endpoint"`
	VenueName     string `json:"venue_name"`
	VenueSlug     string `json:"venue_slug"`

	// Paths
	DBPath      string `json:"db_path"`
	TemplateDir string `json:"template_dir"`
	ConfigPath  string `json:"-"`
}

// Default returns a Config populated with sensible defaults.
func Default() *Config {
	return &Config{
		CaptureMode:     ModeTCP,
		ListenAddr:      ":9100",
		PrinterAddr:     "192.168.1.100:9100",
		USBDevice:       "/dev/usb/lp0",
		USBForward:      "",
		FilePath:        "/tmp/docket-receipt.bin",
		SerialPort:      "/dev/ttyUSB0",
		SerialBaud:      9600,
		PrinterType:     "thermal",
		PrinterCodePage: "windows-1252",
		CUPSQueue:       "",
		Enrolment:       Enrolment{State: StateUnknown},
		RetainRawBytes:  true,
		RetainRawDays:   30,
		RetainRawMaxKB:  256,
		// Kept at the historical path so upgrading an existing install does not
		// orphan its queued receipts. Container deployments set DB_PATH to /data.
		DBPath:        "/var/lib/docket/docket.db",
		CloudEndpoint: "https://tabeza.co.ke/api/printer/relay",
	}
}

// Load reads configuration from a JSON file, merges with defaults, then applies
// DOCKET_* environment overrides. A missing file is not an error: containers and
// gateway deployments configure the agent entirely through the environment.
func Load(path string) (*Config, error) {
	cfg := Default()
	cfg.ConfigPath = path

	if path != "" {
		data, err := os.ReadFile(path)
		switch {
		case err == nil:
			if err := json.Unmarshal(data, cfg); err != nil {
				return nil, fmt.Errorf("parse config: %w", err)
			}
		case os.IsNotExist(err):
			// keep defaults
		default:
			return nil, fmt.Errorf("read config: %w", err)
		}
	}

	applyEnv(cfg)
	normalise(cfg)
	return cfg, nil
}

// applyEnv overlays DOCKET_* environment variables (FAST_* is accepted as a
// compatibility fallback for boxes provisioned before the rename).
func applyEnv(c *Config) {
	envStr("BAR_ID", &c.BarID)
	envStr("CLOUD_ENDPOINT", &c.CloudEndpoint)
	envStr("API_KEY", &c.APIKey)
	envBool("ONLINE_PARSE_ENABLED", &c.OnlineParseEnabled)

	envStr("CAPTURE_MODE", (*string)(&c.CaptureMode))
	envStr("LISTEN_ADDR", &c.ListenAddr)
	// PRINTER_ADDR may legitimately be empty: that is capture-only mode for the
	// store gateway, so an explicitly-set empty value must win over the default.
	envStrSet("PRINTER_ADDR", &c.PrinterAddr)
	envStr("USB_DEVICE", &c.USBDevice)
	envStr("USB_FORWARD", &c.USBForward)
	envStr("FILE_PATH", &c.FilePath)
	envStr("SERIAL_PORT", &c.SerialPort)
	envInt("SERIAL_BAUD", &c.SerialBaud)
	envStr("PRINTER_TYPE", &c.PrinterType)
	envStr("PRINTER_CODE_PAGE", &c.PrinterCodePage)
	envStr("CUPS_QUEUE", &c.CUPSQueue)

	envBool("STANDALONE", &c.Standalone)
	envStr("RELAY_ENDPOINT", &c.RelayEndpoint)
	envStr("VENUE_NAME", &c.VenueName)
	envStr("VENUE_SLUG", &c.VenueSlug)

	envStr("DB_PATH", &c.DBPath)
	envStr("TEMPLATE_DIR", &c.TemplateDir)
	envStr("ENROLMENT_STATE", (*string)(&c.Enrolment.State))

	envBool("RETAIN_RAW_BYTES", &c.RetainRawBytes)
	envInt("RETAIN_RAW_DAYS", &c.RetainRawDays)
	envInt("RETAIN_RAW_MAX_KB", &c.RetainRawMaxKB)
}

func envValue(key string) string {
	for _, prefix := range []string{"DOCKET_", "FAST_"} {
		if v := strings.TrimSpace(os.Getenv(prefix + key)); v != "" {
			return v
		}
	}
	return ""
}

func envStr(key string, dst *string) {
	if v := envValue(key); v != "" {
		*dst = v
	}
}

// envStrSet applies the value even when it is empty, for settings where "" has a
// meaning (an empty printer address selects capture-only mode).
func envStrSet(key string, dst *string) {
	for _, prefix := range []string{"DOCKET_", "FAST_"} {
		if v, ok := os.LookupEnv(prefix + key); ok {
			*dst = strings.TrimSpace(v)
			return
		}
	}
}

func envBool(key string, dst *bool) {
	if v := envValue(key); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			*dst = b
		}
	}
}

func envInt(key string, dst *int) {
	if v := envValue(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			*dst = n
		}
	}
}

// normalise fills fields that older config files do not carry.
func normalise(c *Config) {
	if c.Enrolment.State == "" {
		c.Enrolment.State = StateUnknown
	}
	if c.RetainRawDays <= 0 {
		c.RetainRawDays = 30
	}
	if c.RetainRawMaxKB <= 0 {
		c.RetainRawMaxKB = 256
	}
	if c.TemplateDir == "" {
		c.TemplateDir = "/var/lib/docket/templates"
	}
}

// Save persists the current configuration atomically.
func (c *Config) Save() error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.saveUnsafe()
}

// Get safely returns a copy of the current config values.
func (c *Config) Get() Config {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return *c
}

// Update safely updates config fields and persists.
func (c *Config) Update(fn func(*Config)) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	fn(c)
	return c.saveUnsafe()
}

// saveUnsafe writes the config when a path is known. With no path (an
// env-only container), updates are kept in memory and the environment stays
// the source of truth — that is intentional, not an error.
func (c *Config) saveUnsafe() error {
	if c.ConfigPath == "" {
		return nil
	}
	dir := filepath.Dir(c.ConfigPath)
	if err := os.MkdirAll(dir, 0750); err != nil {
		return err
	}
	tmp := c.ConfigPath + ".tmp"
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, c.ConfigPath)
}
