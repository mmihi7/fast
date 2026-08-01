package config

import (
	"os"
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