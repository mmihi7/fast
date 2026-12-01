package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadAndSave(t *testing.T) {
	path := "test_config.json"
	defer os.Remove(path)

	cfg := Default()
	cfg.ConfigPath = path
	cfg.BarID = "test-bar-001"

	if err := cfg.Save(); err != nil {
		t.Fatalf("save: %v", err)
	}

	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	if loaded.BarID != "test-bar-001" {
		t.Errorf("bar_id mismatch: got %q", loaded.BarID)
	}
}

// A container has no config file: everything comes from the environment.
func TestEnvOnlyConfig(t *testing.T) {
	t.Setenv("DOCKET_BAR_ID", "store-42")
	t.Setenv("DOCKET_CAPTURE_MODE", "tcp")
	t.Setenv("DOCKET_PRINTER_ADDR", "")
	t.Setenv("DOCKET_DB_PATH", "/data/fast.db")
	t.Setenv("DOCKET_ONLINE_PARSE_ENABLED", "true")

	cfg, err := Load(filepath.Join(t.TempDir(), "does-not-exist.json"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.BarID != "store-42" {
		t.Errorf("bar_id: got %q", cfg.BarID)
	}
	if cfg.CaptureMode != ModeTCP {
		t.Errorf("capture_mode: got %q", cfg.CaptureMode)
	}
	if cfg.DBPath != "/data/fast.db" {
		t.Errorf("db_path: got %q", cfg.DBPath)
	}
	if !cfg.OnlineParseEnabled {
		t.Error("online_parse_enabled: want true")
	}
	if cfg.PrinterAddr != "" {
		t.Errorf("printer_addr: got %q, want empty (capture-only mode)", cfg.PrinterAddr)
	}
	if cfg.Enrolment.State != StateUnknown {
		t.Errorf("enrolment state: got %q, want unknown", cfg.Enrolment.State)
	}
}

// FAST_* remains a compatibility fallback for boxes provisioned before the rename.
func TestLegacyEnvFallback(t *testing.T) {
	t.Setenv("FAST_BAR_ID", "legacy-venue")

	cfg, err := Load(filepath.Join(t.TempDir(), "missing.json"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.BarID != "legacy-venue" {
		t.Errorf("bar_id: got %q", cfg.BarID)
	}
}

// Updating a config with no path must not error: the environment is the source
// of truth in that deployment.
func TestUpdateWithoutPathDoesNotFail(t *testing.T) {
	cfg := Default()
	if err := cfg.Update(func(c *Config) { c.Enrolment.State = StateLearning }); err != nil {
		t.Fatalf("update: %v", err)
	}
	if got := cfg.Get().Enrolment.State; got != StateLearning {
		t.Errorf("state: got %q", got)
	}
}
