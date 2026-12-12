package agy

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atakanttl/tokleft/internal/report"
)

func fixturePath(name string) string {
	return filepath.Join("..", "..", "..", "testdata", "agy", name)
}

func installFakeAgy(t *testing.T, scriptBody string) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "agy")
	content := "#!/bin/sh\n" + scriptBody + "\n"
	if err := os.WriteFile(bin, []byte(content), 0o755); err != nil {
		t.Fatalf("write fake agy: %v", err)
	}
	t.Setenv("PATH", dir)
}

func TestDetect(t *testing.T) {
	p := New()
	if p.ID() != "agy" {
		t.Fatalf("ID() = %q, want %q", p.ID(), "agy")
	}

	t.Setenv("PATH", t.TempDir())
	if p.Detect() {
		t.Fatal("Detect() = true when agy not on PATH, want false")
	}

	installFakeAgy(t, "exit 0")
	if !p.Detect() {
		t.Fatal("Detect() = false when agy on PATH, want true")
	}
}

func TestFetchHappyPath(t *testing.T) {
	fixture := fixturePath("usage_ok.json")
	installFakeAgy(t, "/bin/cat "+fixture)

	var debugCalls int
	var debugProvider, debugLabel string
	origHook := report.DebugHook
	report.DebugHook = func(provider, label string, raw []byte) {
		debugCalls++
		debugProvider = provider
		debugLabel = label
	}
	t.Cleanup(func() { report.DebugHook = origHook })

	rep, err := New().Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	if debugCalls != 1 || debugProvider != "agy" || debugLabel != "usage" {
		t.Fatalf("DebugHook = (%d, %q, %q), want (1, agy, usage)", debugCalls, debugProvider, debugLabel)
	}
	if rep.Provider != "agy" || rep.Source != report.SourceLive || rep.Stale {
		t.Fatalf("unexpected report metadata: %+v", rep)
	}
	if len(rep.Windows) != 4 {
		t.Fatalf("len(Windows) = %d, want 4", len(rep.Windows))
	}

	// Gemini weekly: remaining_fraction 0.35 -> used 65, left 35, resetsAt set
	w0 := rep.Windows[0]
	if w0.Group != "Gemini" || w0.Kind != report.KindWeekly || w0.UsedPct != 65 || w0.LeftPct != 35 || w0.Limited {
		t.Fatalf("window[0] = %+v, unexpected", w0)
	}
	wantReset, _ := time.Parse(time.RFC3339, "2026-12-13T05:49:38Z")
	if w0.ResetsAt == nil || !w0.ResetsAt.Equal(wantReset) {
		t.Fatalf("window[0].ResetsAt = %v, want %v", w0.ResetsAt, wantReset)
	}

	// Gemini 5h: remaining_fraction 1 -> window not started -> ResetsAt nil even though reset_time was present
	w1 := rep.Windows[1]
	if w1.Group != "Gemini" || w1.Kind != report.Kind5h || w1.UsedPct != 0 || w1.LeftPct != 100 || w1.ResetsAt != nil {
		t.Fatalf("window[1] = %+v, want not-started (ResetsAt nil)", w1)
	}

	// Claude/GPT weekly & 5h
	w2 := rep.Windows[2]
	if w2.Group != "Claude/GPT" || w2.Kind != report.KindWeekly || w2.LeftPct != 100 || w2.ResetsAt != nil {
		t.Fatalf("window[2] = %+v, unexpected", w2)
	}
	w3 := rep.Windows[3]
	if w3.Group != "Claude/GPT" || w3.Kind != report.Kind5h || w3.LeftPct != 100 || w3.ResetsAt != nil {
		t.Fatalf("window[3] = %+v, unexpected", w3)
	}
}

func TestFetchRateLimited(t *testing.T) {
	installFakeAgy(t, "/bin/cat "+fixturePath("usage_limited.json"))

	rep, err := New().Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	if len(rep.Windows) != 1 {
		t.Fatalf("len(Windows) = %d, want 1", len(rep.Windows))
	}
	w := rep.Windows[0]
	if !w.Limited || w.UsedPct != 100 || w.LeftPct != 0 {
		t.Fatalf("window = %+v, want Limited=true UsedPct=100 LeftPct=0", w)
	}
}

func TestFetchMissingAndGenericGroup(t *testing.T) {
	installFakeAgy(t, "/bin/cat "+fixturePath("usage_partial.json"))

	rep, err := New().Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	if len(rep.Windows) != 1 {
		t.Fatalf("len(Windows) = %d, want 1 (missing remaining_fraction skipped)", len(rep.Windows))
	}
	w := rep.Windows[0]
	if w.Group != "Custom" || w.Kind != report.KindWeekly || w.UsedPct != 50 || w.ResetsAt != nil {
		t.Fatalf("window = %+v, unexpected", w)
	}
}

func TestFetchErrors(t *testing.T) {
	t.Run("non-success status", func(t *testing.T) {
		installFakeAgy(t, "/bin/cat "+fixturePath("usage_error.json"))
		_, err := New().Fetch(context.Background())
		if err == nil || !strings.Contains(err.Error(), "not logged in") {
			t.Fatalf("err = %v, want 'not logged in'", err)
		}
	})

	t.Run("non-zero exit with stderr", func(t *testing.T) {
		installFakeAgy(t, "echo 'auth failed' >&2; exit 1")
		_, err := New().Fetch(context.Background())
		if err == nil || !strings.Contains(err.Error(), "auth failed") {
			t.Fatalf("err = %v, want 'auth failed'", err)
		}
	})

	t.Run("invalid json", func(t *testing.T) {
		installFakeAgy(t, "echo 'not json'")
		_, err := New().Fetch(context.Background())
		if err == nil || !strings.Contains(err.Error(), "invalid JSON") {
			t.Fatalf("err = %v, want invalid JSON error", err)
		}
	})
}
