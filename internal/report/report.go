// Package report holds the normalized types shared by all providers and renderers.
// This is the frozen contract between packages (see DESIGN.md §5–6). Do not change
// field names or semantics without updating every provider and renderer.
package report

import (
	"context"
	"fmt"
	"time"
)

// Window kinds.
const (
	Kind5h      = "5h"
	KindWeekly  = "weekly"
	KindMonthly = "monthly"
)

// Source values.
const (
	SourceLive  = "live"
	SourceCache = "cache"
)

type Window struct {
	Group    string     `json:"group,omitempty"` // agy model group, codex limit id, claude scope
	Kind     string     `json:"kind"`            // Kind5h | KindWeekly | KindMonthly | other raw kind
	UsedPct  float64    `json:"used_pct"`        // 0–100, canonical
	LeftPct  float64    `json:"left_pct"`        // 100 - UsedPct; set via NewWindow / Normalize
	ResetsAt *time.Time `json:"resets_at"`       // nil = window not started
	Limited  bool       `json:"limited"`         // hard-stopped right now
}

type Report struct {
	Provider  string    `json:"provider"`
	Plan      string    `json:"plan,omitempty"`
	Windows   []Window  `json:"windows"`
	Notes     []string  `json:"notes,omitempty"`
	Source    string    `json:"source"` // SourceLive | SourceCache
	FetchedAt time.Time `json:"fetched_at"`
	Stale     bool      `json:"stale"`
	Error     string    `json:"error,omitempty"`
}

// Provider is implemented by each package under internal/provider.
// Fetch returns a Report (possibly Stale, from a fallback) or an error when
// no data at all could be obtained. Error strings must be short, user-facing,
// and actionable (e.g. "not logged in — run 'claude'"). Never include secrets.
type Provider interface {
	ID() string   // "agy" | "claude" | "codex" | "opencode-go"
	Detect() bool // installed / has state on disk
	Fetch(ctx context.Context) (Report, error)
}

// NewWindow builds a Window from a used percentage, clamping to [0,100].
func NewWindow(group, kind string, usedPct float64, resetsAt *time.Time, limited bool) Window {
	if usedPct < 0 {
		usedPct = 0
	}
	if usedPct > 100 {
		usedPct = 100
	}
	return Window{Group: group, Kind: kind, UsedPct: usedPct, LeftPct: 100 - usedPct, ResetsAt: resetsAt, Limited: limited}
}

// KindFromMinutes maps a window duration to a kind: 300→"5h", 10080→"weekly",
// otherwise "<N>h" (whole hours) or "<N>d" (whole days) or "<N>m".
func KindFromMinutes(mins int) string {
	switch {
	case mins == 300:
		return Kind5h
	case mins == 10080:
		return KindWeekly
	case mins > 0 && mins%1440 == 0:
		return fmt.Sprintf("%dd", mins/1440)
	case mins > 0 && mins%60 == 0:
		return fmt.Sprintf("%dh", mins/60)
	default:
		return fmt.Sprintf("%dm", mins)
	}
}

// TimePtr is a small helper for optional times.
func TimePtr(t time.Time) *time.Time { return &t }

// DebugHook, when non-nil, receives raw provider responses for --debug.
// Providers call Debug(...) after each raw response (HTTP body, subprocess
// stdout, cache file excerpt). cmd/tokleft installs a hook that redacts
// secrets (internal/redact) and prints to stderr. Providers must still never
// pass request headers or tokens here.
var DebugHook func(provider, label string, raw []byte)

// Debug forwards raw data to DebugHook if set.
func Debug(provider, label string, raw []byte) {
	if DebugHook != nil {
		DebugHook(provider, label, raw)
	}
}
