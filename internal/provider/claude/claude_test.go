package claude

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/atakanttl/tokleft/internal/report"
)

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "claude", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return b
}

func writeCredentials(t *testing.T, path, token string, expiresAt int64) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	payload := fmt.Sprintf(`{"claudeAiOauth":{"accessToken":%q,"expiresAt":%d}}`, token, expiresAt)
	if err := os.WriteFile(path, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestParseUsage_HappyPathLimits(t *testing.T) {
	rep, err := parseUsage(readFixture(t, "usage_live.json"))
	if err != nil {
		t.Fatalf("parseUsage: %v", err)
	}
	if rep.Provider != "claude" {
		t.Fatalf("Provider = %q, want claude", rep.Provider)
	}
	if len(rep.Windows) != 3 {
		t.Fatalf("len(Windows) = %d, want 3", len(rep.Windows))
	}

	w0 := rep.Windows[0]
	if w0.Kind != report.Kind5h || w0.Group != "" || w0.UsedPct != 2.1 || w0.Limited {
		t.Errorf("w0 = %+v", w0)
	}
	if w0.ResetsAt == nil {
		t.Errorf("w0.ResetsAt is nil")
	}

	w1 := rep.Windows[1]
	if w1.Kind != report.KindWeekly || w1.Group != "" || w1.UsedPct != 50.2 || w1.Limited {
		t.Errorf("w1 = %+v", w1)
	}

	w2 := rep.Windows[2]
	if w2.Kind != report.KindWeekly || w2.Group != "Sonnet" || w2.UsedPct != 11.5 {
		t.Errorf("w2 = %+v", w2)
	}
	if len(rep.Notes) != 0 {
		t.Errorf("unexpected notes: %v", rep.Notes)
	}
}

func TestParseUsage_LegacyAndExtraUsage(t *testing.T) {
	rep, err := parseUsage(readFixture(t, "usage_legacy.json"))
	if err != nil {
		t.Fatalf("parseUsage: %v", err)
	}
	if len(rep.Windows) != 3 {
		t.Fatalf("len(Windows) = %d, want 3 (seven_day_sonnet is null)", len(rep.Windows))
	}
	if rep.Windows[0].Kind != report.Kind5h || rep.Windows[0].UsedPct != 15 {
		t.Errorf("w0 = %+v", rep.Windows[0])
	}
	if rep.Windows[1].Kind != report.KindWeekly || rep.Windows[1].Group != "" || rep.Windows[1].UsedPct != 42 {
		t.Errorf("w1 = %+v", rep.Windows[1])
	}
	if rep.Windows[2].Kind != report.KindWeekly || rep.Windows[2].Group != "opus" || rep.Windows[2].UsedPct != 80 {
		t.Errorf("w2 = %+v", rep.Windows[2])
	}
	if len(rep.Notes) != 1 || !strings.Contains(rep.Notes[0], "12.50 / 50.00 USD") {
		t.Errorf("Notes = %v, want extra usage note", rep.Notes)
	}
}

func TestParseUsage_LimitedAndNotStarted(t *testing.T) {
	rep, err := parseUsage(readFixture(t, "usage_limited.json"))
	if err != nil {
		t.Fatalf("parseUsage: %v", err)
	}
	if len(rep.Windows) != 2 {
		t.Fatalf("len(Windows) = %d, want 2", len(rep.Windows))
	}
	if !rep.Windows[0].Limited || rep.Windows[0].LeftPct != 0 {
		t.Errorf("w0 = %+v, want Limited=true LeftPct=0", rep.Windows[0])
	}
	if rep.Windows[1].ResetsAt != nil || rep.Windows[1].LeftPct != 100 || rep.Windows[1].Limited {
		t.Errorf("w1 = %+v, want ResetsAt=nil LeftPct=100", rep.Windows[1])
	}
}

func TestParseUsage_MissingAndUnknownFields(t *testing.T) {
	rep, err := parseUsage(readFixture(t, "usage_missing_fields.json"))
	if err != nil {
		t.Fatalf("parseUsage: %v", err)
	}
	if len(rep.Windows) != 2 {
		t.Fatalf("len(Windows) = %d, want 2 (session has null percent)", len(rep.Windows))
	}
	if rep.Windows[0].ResetsAt != nil {
		t.Errorf("expected nil ResetsAt for invalid timestamp, got %v", rep.Windows[0].ResetsAt)
	}
	if rep.Windows[1].Group != "weekly_opus" {
		t.Errorf("expected Group=weekly_opus when scope is null, got %q", rep.Windows[1].Group)
	}
}

func TestParseUsage_InvalidJSON(t *testing.T) {
	if _, err := parseUsage([]byte(`{not json`)); err == nil {
		t.Fatal("expected error for invalid JSON")
	}
}

func TestFetch_LiveSuccess(t *testing.T) {
	home := t.TempDir()
	cfgDir := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", cfgDir)
	t.Setenv("PATH", "") // disable keychain lookup

	futureMs := time.Now().Add(time.Hour).UnixMilli()
	writeCredentials(t, filepath.Join(cfgDir, ".credentials.json"), "dummy-token-value", futureMs)
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), readFixture(t, "claude_json_cache.json"), 0o600); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/oauth/usage" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer dummy-token-value" {
			t.Errorf("Authorization = %q", got)
		}
		if got := r.Header.Get("anthropic-beta"); got != "oauth-2025-04-20" {
			t.Errorf("anthropic-beta = %q", got)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(readFixture(t, "usage_live.json"))
	}))
	defer srv.Close()
	t.Setenv("TOKLEFT_CLAUDE_URL", srv.URL)

	var debugLabel string
	var debugBody []byte
	prevHook := report.DebugHook
	report.DebugHook = func(p, label string, raw []byte) {
		if p == "claude" {
			debugLabel = label
			debugBody = append([]byte(nil), raw...)
		}
	}
	defer func() { report.DebugHook = prevHook }()

	rep, err := New().Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if rep.Source != report.SourceLive || rep.Stale {
		t.Errorf("Source=%q Stale=%v, want live/false", rep.Source, rep.Stale)
	}
	if rep.Plan != "default_claude_ai" {
		t.Errorf("Plan = %q, want default_claude_ai", rep.Plan)
	}
	if len(rep.Windows) != 3 {
		t.Errorf("len(Windows) = %d, want 3", len(rep.Windows))
	}
	if debugLabel != "usage" || len(debugBody) == 0 {
		t.Errorf("DebugHook not called properly: label=%q len=%d", debugLabel, len(debugBody))
	}
	if strings.Contains(string(debugBody), "dummy-token-value") {
		t.Errorf("DebugHook leaked token")
	}
}

func TestFetch_ExpiredTokenFallsBackToCache(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("PATH", "")

	pastMs := time.Now().Add(-time.Hour).UnixMilli()
	writeCredentials(t, filepath.Join(home, ".claude", ".credentials.json"), "expired-dummy", pastMs)
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), readFixture(t, "claude_json_cache.json"), 0o600); err != nil {
		t.Fatal(err)
	}

	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	t.Setenv("TOKLEFT_CLAUDE_URL", srv.URL)

	rep, err := New().Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if called {
		t.Error("expected no HTTP call when token is expired")
	}
	if !rep.Stale || rep.Source != report.SourceCache {
		t.Errorf("Stale=%v Source=%q, want true/cache", rep.Stale, rep.Source)
	}
	if rep.FetchedAt.UnixMilli() != 1797114638000 {
		t.Errorf("FetchedAt = %d ms, want 1797114638000", rep.FetchedAt.UnixMilli())
	}
	if rep.Plan != "default_claude_ai" {
		t.Errorf("Plan = %q, want default_claude_ai", rep.Plan)
	}
	if len(rep.Notes) == 0 || rep.Notes[0] != "open Claude Code to refresh" {
		t.Errorf("Notes = %v, want ['open Claude Code to refresh']", rep.Notes)
	}
}

func TestFetch_HTTPStatusFallbacks(t *testing.T) {
	cases := []struct {
		name         string
		status       int
		wantAuthNote bool
	}{
		{"401", http.StatusUnauthorized, true},
		{"429", http.StatusTooManyRequests, false},
		{"503", http.StatusServiceUnavailable, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			cfgDir := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("CLAUDE_CONFIG_DIR", cfgDir)
			t.Setenv("PATH", "")

			futureMs := time.Now().Add(time.Hour).UnixMilli()
			writeCredentials(t, filepath.Join(cfgDir, ".credentials.json"), "dummy-tok", futureMs)
			// Put .claude.json in CLAUDE_CONFIG_DIR to test that override too.
			if err := os.WriteFile(filepath.Join(cfgDir, ".claude.json"), readFixture(t, "claude_json_cache.json"), 0o600); err != nil {
				t.Fatal(err)
			}

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
			}))
			defer srv.Close()
			t.Setenv("TOKLEFT_CLAUDE_URL", srv.URL)

			rep, err := New().Fetch(context.Background())
			if err != nil {
				t.Fatalf("Fetch: %v", err)
			}
			if !rep.Stale || rep.Source != report.SourceCache {
				t.Errorf("Stale=%v Source=%q, want true/cache", rep.Stale, rep.Source)
			}
			hasNote := len(rep.Notes) > 0 && rep.Notes[0] == "open Claude Code to refresh"
			if hasNote != tc.wantAuthNote {
				t.Errorf("hasNote=%v, want %v (notes=%v)", hasNote, tc.wantAuthNote, rep.Notes)
			}
		})
	}
}

func TestFetch_NetworkErrorFallsBackToCache(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("PATH", "")

	futureMs := time.Now().Add(time.Hour).UnixMilli()
	writeCredentials(t, filepath.Join(home, ".claude", ".credentials.json"), "dummy-tok", futureMs)
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), readFixture(t, "claude_json_cache.json"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Closed server triggers immediate connection refused.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	srv.Close()
	t.Setenv("TOKLEFT_CLAUDE_URL", srv.URL)

	rep, err := New().Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if !rep.Stale || rep.Source != report.SourceCache {
		t.Errorf("Stale=%v Source=%q, want true/cache", rep.Stale, rep.Source)
	}
}

func TestFetch_NotLoggedInAndAPIKeyMode(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("PATH", "")
	t.Setenv("ANTHROPIC_API_KEY", "")

	_, err := New().Fetch(context.Background())
	if err == nil || !strings.Contains(err.Error(), "not logged in") {
		t.Errorf("err = %v, want 'not logged in'", err)
	}

	t.Setenv("ANTHROPIC_API_KEY", "dummy-api-key")
	_, err = New().Fetch(context.Background())
	if err == nil || !strings.Contains(err.Error(), "API key mode") {
		t.Errorf("err = %v, want 'API key mode'", err)
	}
}

func TestFetch_KeychainAndLaterExpiresAtWins(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("keychain lookup is macOS-only")
	}

	home := t.TempDir()
	binDir := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("PATH", binDir)

	earlierMs := time.Now().Add(10 * time.Minute).UnixMilli()
	laterMs := time.Now().Add(2 * time.Hour).UnixMilli()
	writeCredentials(t, filepath.Join(home, ".claude", ".credentials.json"), "file-token", earlierMs)

	kcJSON, _ := json.Marshal(map[string]any{
		"claudeAiOauth": map[string]any{
			"accessToken": "keychain-token",
			"expiresAt":   laterMs,
		},
	})
	script := fmt.Sprintf("#!/bin/sh\necho '%s'\n", string(kcJSON))
	if err := os.WriteFile(filepath.Join(binDir, "security"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(readFixture(t, "usage_live.json"))
	}))
	defer srv.Close()
	t.Setenv("TOKLEFT_CLAUDE_URL", srv.URL)

	if _, err := New().Fetch(context.Background()); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if gotAuth != "Bearer keychain-token" {
		t.Errorf("Authorization = %q, want 'Bearer keychain-token'", gotAuth)
	}
}

func TestDetect(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("PATH", "")

	p := New()
	if p.ID() != "claude" {
		t.Errorf("ID() = %q", p.ID())
	}
	if p.Detect() {
		t.Error("Detect() = true in empty env, want false")
	}

	writeCredentials(t, filepath.Join(home, ".claude", ".credentials.json"), "tok", 1234)
	if !p.Detect() {
		t.Error("Detect() = false with credentials file, want true")
	}
}
