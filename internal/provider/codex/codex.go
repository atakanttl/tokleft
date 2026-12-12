// Package codex implements the codex provider (DESIGN.md §7). STUB — to be replaced.
package codex

import (
	"context"
	"errors"

	"github.com/atakanttl/tokleft/internal/report"
)

type provider struct{}

// New returns the codex provider.
func New() report.Provider { return provider{} }

func (provider) ID() string   { return "codex" }
func (provider) Detect() bool { return false }
func (provider) Fetch(ctx context.Context) (report.Report, error) {
	return report.Report{}, errors.New("not implemented")
}
