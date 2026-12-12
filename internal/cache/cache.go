// Package cache stores and loads per-provider Report snapshots on disk.
// Cache entries contain only normalized quota reports (never credentials).
package cache

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/atakanttl/tokleft/internal/report"
)

// DefaultStaleMaxAge is the maximum age of a cached report used as a fallback
// when a live provider fetch fails.
const DefaultStaleMaxAge = 24 * time.Hour

// Entry is the on-disk JSON envelope for a cached provider report.
type Entry struct {
	CachedAt time.Time     `json:"cached_at"`
	Report   report.Report `json:"report"`
}

// Store reads and writes per-provider cache files in a directory.
type Store struct {
	dir string
	now func() time.Time
}

// New returns a Store rooted at dir using clock now.
// If dir is empty, DefaultDir() is used. If now is nil, time.Now is used.
func New(dir string, now func() time.Time) *Store {
	if dir == "" {
		dir = DefaultDir()
	}
	if now == nil {
		now = time.Now
	}
	return &Store{dir: dir, now: now}
}

// DefaultDir returns $XDG_CACHE_HOME/tokleft or ~/.cache/tokleft.
// Returns "" if neither XDG_CACHE_HOME nor a home directory can be resolved.
func DefaultDir() string {
	if xdg := os.Getenv("XDG_CACHE_HOME"); xdg != "" {
		return filepath.Join(xdg, "tokleft")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".cache", "tokleft")
}

// Put atomically writes rep to <dir>/<providerID>.json.
func (s *Store) Put(providerID string, rep report.Report) error {
	if s == nil || s.dir == "" || providerID == "" {
		return nil
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}

	entry := Entry{
		CachedAt: s.now().UTC(),
		Report:   rep,
	}
	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}

	f, err := os.CreateTemp(s.dir, providerID+".*.tmp")
	if err != nil {
		return err
	}
	tmpName := f.Name()
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(tmpName)
	}

	if err := f.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if _, err := f.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}

	dst := filepath.Join(s.dir, providerID+".json")
	if err := os.Rename(tmpName, dst); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// Get returns a cached report if it was written within maxAge (<= maxAge).
// Returns (zero, false) when maxAge <= 0, on miss, expiry, or corrupt/unreadable file.
func (s *Store) Get(providerID string, maxAge time.Duration) (report.Report, bool) {
	if s == nil || s.dir == "" || providerID == "" || maxAge <= 0 {
		return report.Report{}, false
	}
	entry, ok := s.load(providerID)
	if !ok {
		return report.Report{}, false
	}
	now := s.now()
	if now.Sub(entry.CachedAt) > maxAge {
		return report.Report{}, false
	}
	rep := entry.Report
	rep.Source = report.SourceCache
	NormalizeWindows(rep.Windows, now)
	return rep, true
}

// GetStale returns a cached report younger than maxAge (< maxAge) for fallback
// when a live fetch fails. It sets Stale=true, Source="cache", clears Error,
// keeps the original FetchedAt, and normalizes past-reset windows.
func (s *Store) GetStale(providerID string, maxAge time.Duration) (report.Report, bool) {
	if s == nil || s.dir == "" || providerID == "" || maxAge <= 0 {
		return report.Report{}, false
	}
	entry, ok := s.load(providerID)
	if !ok {
		return report.Report{}, false
	}
	now := s.now()
	if now.Sub(entry.CachedAt) >= maxAge {
		return report.Report{}, false
	}
	rep := entry.Report
	rep.Stale = true
	rep.Source = report.SourceCache
	rep.Error = ""
	NormalizeWindows(rep.Windows, now)
	return rep, true
}

func (s *Store) load(providerID string) (Entry, bool) {
	path := filepath.Join(s.dir, providerID+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		return Entry{}, false
	}
	var entry Entry
	if err := json.Unmarshal(data, &entry); err != nil {
		return Entry{}, false
	}
	if entry.CachedAt.IsZero() {
		return Entry{}, false
	}
	return entry, true
}

// NormalizeWindows resets any window whose ResetsAt is in the past (<= now)
// to UsedPct=0, LeftPct=100, ResetsAt=nil, Limited=false.
func NormalizeWindows(windows []report.Window, now time.Time) {
	for i := range windows {
		if windows[i].ResetsAt != nil && !windows[i].ResetsAt.After(now) {
			windows[i].UsedPct = 0
			windows[i].LeftPct = 100
			windows[i].ResetsAt = nil
			windows[i].Limited = false
		}
	}
}
