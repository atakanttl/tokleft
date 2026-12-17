package cache

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/atakanttl/tokleft/internal/report"
)

func TestPutAndGetHitMissExpiry(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tokleft")
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	s := New(dir, func() time.Time { return now })

	// Miss before anything is written.
	if _, ok := s.Get("claude", 60*time.Second); ok {
		t.Fatal("expected miss on empty cache")
	}

	future := now.Add(2 * time.Hour)
	rep := report.Report{
		Provider:  "claude",
		Plan:      "max",
		Source:    report.SourceLive,
		FetchedAt: now,
		Windows: []report.Window{
			report.NewWindow("", report.Kind5h, 42, &future, false),
		},
	}
	if err := s.Put("claude", rep); err != nil {
		t.Fatalf("Put failed: %v", err)
	}

	// Verify directory and file permissions and JSON schema.
	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("Stat dir: %v", err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o700 {
		t.Errorf("dir perm = %o, want 0700", perm)
	}
	filePath := filepath.Join(dir, "claude.json")
	fileInfo, err := os.Stat(filePath)
	if err != nil {
		t.Fatalf("Stat file: %v", err)
	}
	if perm := fileInfo.Mode().Perm(); perm != 0o600 {
		t.Errorf("file perm = %o, want 0600", perm)
	}

	raw, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	var env map[string]json.RawMessage
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("Unmarshal envelope: %v", err)
	}
	if _, ok := env["cached_at"]; !ok {
		t.Error("missing cached_at field")
	}
	if _, ok := env["report"]; !ok {
		t.Error("missing report field")
	}

	// maxAge == 0 is always a miss.
	if _, ok := s.Get("claude", 0); ok {
		t.Error("expected miss when maxAge == 0")
	}

	// Advance clock by 30s -> hit with maxAge 60s.
	now = now.Add(30 * time.Second)
	got, ok := s.Get("claude", 60*time.Second)
	if !ok {
		t.Fatal("expected cache hit at 30s")
	}
	if got.Source != report.SourceCache {
		t.Errorf("Source = %q, want %q", got.Source, report.SourceCache)
	}
	if got.Stale {
		t.Error("expected Stale=false on max-age hit")
	}
	if len(got.Windows) != 1 || got.Windows[0].UsedPct != 42 {
		t.Errorf("unexpected windows: %+v", got.Windows)
	}

	// Advance clock to 61s -> expired for maxAge 60s.
	now = now.Add(31 * time.Second)
	if _, ok := s.Get("claude", 60*time.Second); ok {
		t.Fatal("expected cache miss after expiry")
	}
}

func TestGetStaleAndPastResetNormalization(t *testing.T) {
	dir := t.TempDir()
	fetchedAt := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	now := fetchedAt
	s := New(dir, func() time.Time { return now })

	pastReset := fetchedAt.Add(30 * time.Minute)
	futureReset := fetchedAt.Add(5 * time.Hour)

	rep := report.Report{
		Provider:  "codex",
		Source:    report.SourceLive,
		FetchedAt: fetchedAt,
		Error:     "transient", // should be cleared by GetStale
		Windows: []report.Window{
			report.NewWindow("", report.Kind5h, 100, &pastReset, true),
			report.NewWindow("", report.KindWeekly, 25, &futureReset, false),
		},
	}
	if err := s.Put("codex", rep); err != nil {
		t.Fatalf("Put failed: %v", err)
	}

	// 2 hours later: pastReset is in the past, futureReset is still in the future.
	now = fetchedAt.Add(2 * time.Hour)
	stale, ok := s.GetStale("codex", DefaultStaleMaxAge)
	if !ok {
		t.Fatal("expected stale fallback hit at 2h")
	}
	if !stale.Stale {
		t.Error("expected Stale=true")
	}
	if stale.Source != report.SourceCache {
		t.Errorf("Source = %q, want %q", stale.Source, report.SourceCache)
	}
	if !stale.FetchedAt.Equal(fetchedAt) {
		t.Errorf("FetchedAt = %v, want %v", stale.FetchedAt, fetchedAt)
	}
	if stale.Error != "" {
		t.Errorf("Error = %q, want empty", stale.Error)
	}

	// 5h window had ResetsAt in the past -> normalized.
	w5h := stale.Windows[0]
	if w5h.UsedPct != 0 || w5h.LeftPct != 100 || w5h.ResetsAt != nil || w5h.Limited {
		t.Errorf("past-reset window not normalized: %+v", w5h)
	}
	// weekly window still in future -> preserved.
	wWk := stale.Windows[1]
	if wWk.UsedPct != 25 || wWk.LeftPct != 75 || wWk.ResetsAt == nil || !wWk.ResetsAt.Equal(futureReset) {
		t.Errorf("future window altered: %+v", wWk)
	}

	// At exactly 24h -> expired for stale fallback (< 24h).
	now = fetchedAt.Add(24 * time.Hour)
	if _, ok := s.GetStale("codex", DefaultStaleMaxAge); ok {
		t.Fatal("expected stale fallback miss at 24h")
	}
}

func TestCorruptAndUnreadableFilesIgnored(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	s := New(dir, func() time.Time { return now })

	// Corrupt JSON.
	if err := os.WriteFile(filepath.Join(dir, "agy.json"), []byte("{not valid json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Get("agy", 60*time.Second); ok {
		t.Error("expected miss for corrupt JSON")
	}
	if _, ok := s.GetStale("agy", DefaultStaleMaxAge); ok {
		t.Error("expected stale miss for corrupt JSON")
	}

	// Missing cached_at.
	if err := os.WriteFile(filepath.Join(dir, "claude.json"), []byte(`{"report":{"provider":"claude"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Get("claude", 60*time.Second); ok {
		t.Error("expected miss for zero cached_at")
	}

	// Directory in place of file (unreadable as file).
	if err := os.Mkdir(filepath.Join(dir, "codex.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Get("codex", 60*time.Second); ok {
		t.Error("expected miss when cache file is a directory")
	}
}

func TestDefaultDir(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", "/tmp/custom-xdg")
	if got := DefaultDir(); got != filepath.Join("/tmp/custom-xdg", "tokleft") {
		t.Errorf("DefaultDir() = %q, want /tmp/custom-xdg/tokleft", got)
	}

	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("HOME", "/tmp/custom-home")
	if got := DefaultDir(); got != filepath.Join("/tmp/custom-home", ".cache", "tokleft") {
		t.Errorf("DefaultDir() = %q, want /tmp/custom-home/.cache/tokleft", got)
	}
}

func TestLockContentionAndCancel(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, time.Now)

	unlock1, err := s.Lock(context.Background(), "agy")
	if err != nil {
		t.Fatalf("first Lock failed: %v", err)
	}

	// Second lock with short timeout should fail with DeadlineExceeded.
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	if _, err := s.Lock(ctx, "agy"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded while locked, got %v", err)
	}

	// Unlock first, then second lock should succeed.
	unlock1()
	unlock2, err := s.Lock(context.Background(), "agy")
	if err != nil {
		t.Fatalf("Lock after unlock failed: %v", err)
	}
	unlock2()
}
