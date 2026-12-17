package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestLoadMissingFile(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "does-not-exist"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(cfg.Providers) != 0 || cfg.Timeout != 0 || cfg.HasMaxAge || cfg.Format != "" {
		t.Errorf("expected zero config, got %+v", cfg)
	}
}

func TestLoadFileAndEnvOverride(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config")
	content := `
# Comment line
providers = claude, codex
max_age = 45s
timeout = "12s"
format = table
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if !reflect.DeepEqual(cfg.Providers, []string{"claude", "codex"}) {
		t.Errorf("Providers = %v, want [claude codex]", cfg.Providers)
	}
	if cfg.MaxAge != 45*time.Second || !cfg.HasMaxAge {
		t.Errorf("MaxAge = %v (has=%v), want 45s", cfg.MaxAge, cfg.HasMaxAge)
	}
	if cfg.Timeout != 12*time.Second {
		t.Errorf("Timeout = %v, want 12s", cfg.Timeout)
	}
	if cfg.Format != "table" {
		t.Errorf("Format = %q, want table", cfg.Format)
	}

	// Env vars override file values.
	t.Setenv("TOKLEFT_PROVIDERS", "agy go")
	t.Setenv("TOKLEFT_MAX_AGE", "0s")
	t.Setenv("TOKLEFT_TIMEOUT", "5s")
	t.Setenv("TOKLEFT_FORMAT", "json")

	cfg, err = Load(path)
	if err != nil {
		t.Fatalf("Load with env failed: %v", err)
	}
	if !reflect.DeepEqual(cfg.Providers, []string{"agy", "go"}) {
		t.Errorf("Providers = %v, want [agy go]", cfg.Providers)
	}
	if cfg.MaxAge != 0 || !cfg.HasMaxAge {
		t.Errorf("MaxAge = %v (has=%v), want 0", cfg.MaxAge, cfg.HasMaxAge)
	}
	if cfg.Timeout != 5*time.Second {
		t.Errorf("Timeout = %v, want 5s", cfg.Timeout)
	}
	if cfg.Format != "json" {
		t.Errorf("Format = %q, want json", cfg.Format)
	}
}

func TestLoadErrors(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config")

	if err := os.WriteFile(path, []byte("bogus = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Error("expected error for unknown key")
	}

	if err := os.WriteFile(path, []byte("format = yaml\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Error("expected error for invalid format")
	}
}
