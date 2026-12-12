package codex

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atakanttl/tokleft/internal/report"
)

func fixturePath(name string) string {
	return filepath.Join("..", "..", "..", "testdata", "codex", name)
}

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(fixturePath(name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return b
}

func extractRPCResult(t *testing.T, raw []byte) []byte {
	t.Helper()
	var msg struct {
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		t.Fatalf("unmarshal rpc fixture: %v", err)
	}
	return msg.Result
}

func TestParseRPCResult_Happy(t *testing.T) {
	now := time.Unix(1797120000, 0).UTC()
	resBytes := extractRPCResult(t, readFixture(t, "rpc_happy.json"))

	rep, err := parseRPCResult(resBytes, now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if rep.Provider != "codex" {
		t.Errorf("Provider = %q, want codex", rep.Provider)
	}
	if rep.Plan != "plus" {
		t.Errorf("Plan = %q, want plus", rep.Plan)
	}
	if rep.Source != report.SourceLive || rep.Stale {
		t.Errorf("Source=%q Stale=%v, want live/false", rep.Source, rep.Stale)
	}
	if len(rep.Windows) != 2 {
		t.Fatalf("got %d windows, want 2", len(rep.Windows))
	}

	w0 := rep.Windows[0]
	if w0.Group != "" || w0.Kind != report.Kind5h || w0.UsedPct != 25 || w0.LeftPct != 75 || w0.Limited {
		t.Errorf("window[0] = %+v, unexpected", w0)
	}
	if w0.ResetsAt == nil || w0.ResetsAt.Unix() != 1797125791 {
		t.Errorf("window[0].ResetsAt = %v, want 1797125791", w0.ResetsAt)
	}

	w1 := rep.Windows[1]
	if w1.Group != "" || w1.Kind != report.KindWeekly || w1.UsedPct != 22 || w1.LeftPct != 78 || w1.Limited {
		t.Errorf("window[1] = %+v, unexpected", w1)
	}

	if len(rep.Notes) != 1 || rep.Notes[0] != "1 free limit reset available" {
		t.Errorf("Notes = %v, want [1 free limit reset available]", rep.Notes)
	}
}

func TestParseRPCResult_LimitedMultigroupAndNotStarted(t *testing.T) {
	now := time.Unix(1797120000, 0).UTC()
	resBytes := extractRPCResult(t, readFixture(t, "rpc_limited_multigroup.json"))

	rep, err := parseRPCResult(resBytes, now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if rep.Plan != "pro" {
		t.Errorf("Plan = %q, want pro", rep.Plan)
	}
	if len(rep.Windows) != 3 {
		t.Fatalf("got %d windows, want 3", len(rep.Windows))
	}

	// First two from "codex" (Group must be "codex" since there are multiple groups)
	if rep.Windows[0].Group != "codex" || !rep.Windows[0].Limited || rep.Windows[0].UsedPct != 100 {
		t.Errorf("window[0] = %+v, want group=codex limited=true used=100", rep.Windows[0])
	}
	if rep.Windows[1].Group != "codex" || rep.Windows[1].Kind != report.KindWeekly {
		t.Errorf("window[1] = %+v, want group=codex weekly", rep.Windows[1])
	}

	// Third from "codex_research" with limitName "Deep Research" and resetsAt null (not started)
	w2 := rep.Windows[2]
	if w2.Group != "Deep Research" || w2.Kind != report.Kind5h || w2.ResetsAt != nil || w2.Limited {
		t.Errorf("window[2] = %+v, want group='Deep Research' resetsAt=nil limited=false", w2)
	}

	wantNotes := map[string]bool{
		"credits: 12.50":                true,
		"2 free limit resets available": true,
	}
	if len(rep.Notes) != len(wantNotes) {
		t.Fatalf("Notes = %v, want %v", rep.Notes, wantNotes)
	}
	for _, n := range rep.Notes {
		if !wantNotes[n] {
			t.Errorf("unexpected note %q", n)
		}
	}
}

func TestParseRPCResult_FallbackToSingleRateLimitsAndMissingFields(t *testing.T) {
	raw := []byte(`{
		"rateLimits": {
			"limitId": "codex",
			"primary": { "usedPercent": 12.5, "windowDurationMins": 300, "resetsAt": 0 },
			"secondary": { "windowDurationMins": 10080 },
			"planType": "plus",
			"unknownField": 123
		}
	}`)
	rep, err := parseRPCResult(raw, time.Now().UTC())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(rep.Windows) != 1 {
		t.Fatalf("got %d windows, want 1 (secondary missing usedPercent should be skipped)", len(rep.Windows))
	}
	if rep.Windows[0].Group != "" || rep.Windows[0].ResetsAt != nil || rep.Windows[0].UsedPct != 12.5 {
		t.Errorf("window[0] = %+v", rep.Windows[0])
	}
}

func TestParseRPCResult_APIKeyMode(t *testing.T) {
	resBytes := extractRPCResult(t, readFixture(t, "rpc_apikey.json"))
	_, err := parseRPCResult(resBytes, time.Now().UTC())
	if err == nil || !strings.Contains(err.Error(), "API key mode") {
		t.Errorf("err = %v, want API key mode error", err)
	}
}

func TestFetch_AppServerHermetic(t *testing.T) {
	binDir := t.TempDir()
	homeDir := t.TempDir()
	t.Setenv("PATH", binDir)
	t.Setenv("HOME", homeDir)
	t.Setenv("CODEX_HOME", "")

	happy := strings.ReplaceAll(string(readFixture(t, "rpc_happy.json")), "\n", " ")
	script := `#!/bin/sh
read -r line1
read -r line2
read -r line3
printf '{"method":"codex/notification","params":{"ok":true}}\n'
printf '%s\n' '` + happy + `'
sleep 5
`
	if err := os.WriteFile(filepath.Join(binDir, "codex"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	var debugCalls int
	prevHook := report.DebugHook
	report.DebugHook = func(provider, label string, raw []byte) {
		if provider == "codex" && label == "app-server" && len(raw) > 0 {
			debugCalls++
		}
	}
	defer func() { report.DebugHook = prevHook }()

	p := New()
	if !p.Detect() {
		t.Fatal("Detect() = false, want true")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	rep, err := p.Fetch(ctx)
	if err != nil {
		t.Fatalf("Fetch() error: %v", err)
	}
	if debugCalls != 1 {
		t.Errorf("debugCalls = %d, want 1", debugCalls)
	}
	if rep.Source != report.SourceLive || len(rep.Windows) != 2 {
		t.Errorf("unexpected report: %+v", rep)
	}
}

func TestFetch_APIKeyModeDoesNotFallbackToCache(t *testing.T) {
	binDir := t.TempDir()
	codexDir := t.TempDir()
	t.Setenv("PATH", binDir)
	t.Setenv("CODEX_HOME", codexDir)

	// Put a valid rollout file in cache to ensure API key mode does NOT use it.
	sessDir := filepath.Join(codexDir, "sessions", "2026", "12", "12")
	if err := os.MkdirAll(sessDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sessDir, "rollout-2026-12-12T12-00-00-test.jsonl"), readFixture(t, "rollout-2026-12-12T12-00-00-test.jsonl"), 0o644); err != nil {
		t.Fatal(err)
	}

	apikey := strings.ReplaceAll(string(readFixture(t, "rpc_apikey.json")), "\n", " ")
	script := `#!/bin/sh
read -r line1
read -r line2
read -r line3
printf '%s\n' '` + apikey + `'
`
	if err := os.WriteFile(filepath.Join(binDir, "codex"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	_, err := New().Fetch(context.Background())
	if err == nil || !strings.Contains(err.Error(), "API key mode") {
		t.Errorf("err = %v, want API key mode error", err)
	}
}

func TestFetch_FallbackWhenCodexMissingAndExpiredWindow(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no codex binary
	codexDir := t.TempDir()
	t.Setenv("CODEX_HOME", codexDir)

	p := New()
	if p.Detect() {
		t.Fatal("Detect() = true with empty CODEX_HOME and no codex, want false")
	}

	sessDir := filepath.Join(codexDir, "sessions", "2026", "12", "12")
	if err := os.MkdirAll(sessDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Older rollout file
	oldPath := filepath.Join(sessDir, "rollout-2026-12-11T10-00-00-old.jsonl")
	oldContent := `{"timestamp":"2026-12-11T10:00:00Z","type":"event_msg","payload":{"type":"token_count","rate_limits":{"limit_id":"codex","primary":{"used_percent":99,"window_minutes":300,"resets_at":1797000000},"plan_type":"free"}}}` + "\n"
	if err := os.WriteFile(oldPath, []byte(oldContent), 0o644); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(oldPath, oldTime, oldTime)

	// Newer rollout file from fixture
	newPath := filepath.Join(sessDir, "rollout-2026-12-12T12-00-00-test.jsonl")
	if err := os.WriteFile(newPath, readFixture(t, "rollout-2026-12-12T12-00-00-test.jsonl"), 0o644); err != nil {
		t.Fatal(err)
	}

	if !p.Detect() {
		t.Fatal("Detect() = false with rollout file present, want true")
	}

	// Set "now" between primary resets_at (1797106860) and secondary resets_at (1797674090)
	now := time.Unix(1797200000, 0).UTC()
	rep, err := fetchSessionFallback(now)
	if err != nil {
		t.Fatalf("fetchSessionFallback error: %v", err)
	}

	if !rep.Stale || rep.Source != report.SourceCache {
		t.Errorf("Stale=%v Source=%q, want true/cache", rep.Stale, rep.Source)
	}
	if rep.Plan != "plus" {
		t.Errorf("Plan = %q, want plus (from newer file, not older 'free')", rep.Plan)
	}
	wantFetched, _ := time.Parse(time.RFC3339Nano, "2026-12-12T17:13:32.566Z")
	if !rep.FetchedAt.Equal(wantFetched) {
		t.Errorf("FetchedAt = %v, want %v", rep.FetchedAt, wantFetched)
	}
	if len(rep.Windows) != 2 {
		t.Fatalf("got %d windows, want 2", len(rep.Windows))
	}

	// Primary has passed -> 0% used, ResetsAt nil
	w0 := rep.Windows[0]
	if w0.UsedPct != 0 || w0.LeftPct != 100 || w0.ResetsAt != nil || w0.Limited {
		t.Errorf("window[0] = %+v, want reset to 0%% used, nil ResetsAt", w0)
	}
	// Secondary has not passed -> 18% used
	w1 := rep.Windows[1]
	if w1.UsedPct != 18 || w1.LeftPct != 82 || w1.ResetsAt == nil || w1.ResetsAt.Unix() != 1797674090 {
		t.Errorf("window[1] = %+v, want 18%% used", w1)
	}
	if len(rep.Notes) != 1 || rep.Notes[0] != "reset since last seen" {
		t.Errorf("Notes = %v, want [reset since last seen]", rep.Notes)
	}
}

func TestFetch_TimeoutFallsBackToCache(t *testing.T) {
	binDir := t.TempDir()
	codexDir := t.TempDir()
	t.Setenv("PATH", binDir)
	t.Setenv("CODEX_HOME", codexDir)

	sessDir := filepath.Join(codexDir, "sessions", "2026", "12", "12")
	if err := os.MkdirAll(sessDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sessDir, "rollout-2026-12-12T12-00-00-test.jsonl"), readFixture(t, "rollout-2026-12-12T12-00-00-test.jsonl"), 0o644); err != nil {
		t.Fatal(err)
	}

	script := `#!/bin/sh
sleep 5
`
	if err := os.WriteFile(filepath.Join(binDir, "codex"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	rep, err := New().Fetch(ctx)
	if err != nil {
		t.Fatalf("Fetch() error: %v", err)
	}
	if !rep.Stale || rep.Source != report.SourceCache {
		t.Errorf("expected stale cache fallback on timeout, got %+v", rep)
	}
}

func TestFetch_AuthErrorNoCache(t *testing.T) {
	binDir := t.TempDir()
	t.Setenv("PATH", binDir)
	t.Setenv("CODEX_HOME", t.TempDir())

	script := `#!/bin/sh
read -r line1
read -r line2
read -r line3
printf '{"id":2,"error":{"code":-32000,"message":"not logged in — run codex login"}}\n'
`
	if err := os.WriteFile(filepath.Join(binDir, "codex"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	_, err := New().Fetch(context.Background())
	if err == nil || !strings.Contains(err.Error(), "not logged in") {
		t.Errorf("err = %v, want not logged in error", err)
	}
}
