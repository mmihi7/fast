package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// CaptureMode defines how FAST captures printer data.
type CaptureMode string

const (
	ModeTCP    CaptureMode = "tcp"
	ModeUSB    CaptureMode = "usb"
	ModeFile   CaptureMode = "file"
	ModeSerial CaptureMode = "serial"
)

// Config is the single source of truth for FAST configuration.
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

	// Ollama
	OllamaEndpoint string `json:"ollama_endpoint"`
	OllamaModel    string `json:"ollama_model"`

	// Paths
	DBPath     string `json:"db_path"`
	ConfigPath string `json:"-"`
}

// Default returns a Config populated with sensible defaults.
func Default() *Config {
	return &Config{
		CaptureMode:     ModeTCP,
		ListenAddr:      ":9100",
		PrinterAddr:     "192.168.1.100:9100",
		USBDevice:       "/dev/usb/lp0",
		USBForward:      "",
		FilePath:        "/tmp/fast-receipt.bin",
		SerialPort:      "/dev/ttyUSB0",
		SerialBaud:      9600,
		PrinterType:     "thermal",
		PrinterCodePage: "windows-1252",
		OllamaEndpoint:  "http://localhost:11434",
		OllamaModel:     "qwen2.5:1.5b",
		DBPath:          "/var/lib/fast/fast.db",
		CloudEndpoint:   "https://tabeza.co.ke/api/printer/relay",
	}
}

// Load reads configuration from a JSON file, merging with defaults.
func Load(path string) (*Config, error) {
	cfg := Default()
	cfg.ConfigPath = path

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return nil, fmt.Errorf("read config: %w", err)
	}

	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	return cfg, nil
}

// Save persists the current configuration atomically.
func (c *Config) Save() error {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if c.ConfigPath == "" {
		return fmt.Errorf("config path not set")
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

func (c *Config) saveUnsafe() error {
	if c.ConfigPath == "" {
		return fmt.Errorf("config path not set")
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