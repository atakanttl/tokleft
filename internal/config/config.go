// Package config loads optional user defaults from a config file and environment variables.
package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Config holds optional defaults overridden by CLI flags.
type Config struct {
	Providers []string
	Timeout   time.Duration
	MaxAge    time.Duration
	HasMaxAge bool
	Format    string // "", "line", "table", "json"
}

// DefaultPath returns $XDG_CONFIG_HOME/tokleft/config or ~/.config/tokleft/config.
func DefaultPath() string {
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "tokleft", "config")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".config", "tokleft", "config")
}

// Load reads defaults from path (if non-empty and present) and overlays TOKLEFT_* env vars.
func Load(path string) (Config, error) {
	var cfg Config
	if path != "" {
		if err := loadFile(path, &cfg); err != nil {
			return cfg, err
		}
	}
	if err := loadEnv(&cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func loadFile(path string, cfg *Config) error {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return fmt.Errorf("%s:%d: expected key = value", path, lineNo)
		}
		key := strings.ToLower(strings.TrimSpace(k))
		val := unquote(strings.TrimSpace(v))
		if err := applyKey(cfg, key, val); err != nil {
			return fmt.Errorf("%s:%d: %w", path, lineNo, err)
		}
	}
	return sc.Err()
}

func loadEnv(cfg *Config) error {
	if v, ok := os.LookupEnv("TOKLEFT_PROVIDERS"); ok && strings.TrimSpace(v) != "" {
		if err := applyKey(cfg, "providers", v); err != nil {
			return fmt.Errorf("TOKLEFT_PROVIDERS: %w", err)
		}
	}
	if v, ok := os.LookupEnv("TOKLEFT_TIMEOUT"); ok && strings.TrimSpace(v) != "" {
		if err := applyKey(cfg, "timeout", v); err != nil {
			return fmt.Errorf("TOKLEFT_TIMEOUT: %w", err)
		}
	}
	if v, ok := os.LookupEnv("TOKLEFT_MAX_AGE"); ok && strings.TrimSpace(v) != "" {
		if err := applyKey(cfg, "max_age", v); err != nil {
			return fmt.Errorf("TOKLEFT_MAX_AGE: %w", err)
		}
	}
	if v, ok := os.LookupEnv("TOKLEFT_FORMAT"); ok && strings.TrimSpace(v) != "" {
		if err := applyKey(cfg, "format", v); err != nil {
			return fmt.Errorf("TOKLEFT_FORMAT: %w", err)
		}
	}
	return nil
}

func applyKey(cfg *Config, key, val string) error {
	switch key {
	case "providers":
		fields := strings.FieldsFunc(val, func(r rune) bool {
			return r == ',' || r == ' ' || r == '\t'
		})
		cfg.Providers = fields
	case "timeout":
		d, err := time.ParseDuration(val)
		if err != nil || d <= 0 {
			return fmt.Errorf("invalid timeout %q", val)
		}
		cfg.Timeout = d
	case "max_age", "max-age":
		d, err := time.ParseDuration(val)
		if err != nil || d < 0 {
			return fmt.Errorf("invalid max_age %q", val)
		}
		cfg.MaxAge = d
		cfg.HasMaxAge = true
	case "format":
		switch val {
		case "line", "table", "json":
			cfg.Format = val
		default:
			return fmt.Errorf("invalid format %q (expected line, table, or json)", val)
		}
	default:
		return fmt.Errorf("unknown config key %q", key)
	}
	return nil
}

func unquote(s string) string {
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	return s
}
