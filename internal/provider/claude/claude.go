// Package claude implements the claude provider (DESIGN.md §7). STUB — to be replaced.
package claude

import (
	"context"
	"errors"

	"github.com/atakanttl/tokleft/internal/report"
)

type provider struct{}

// New returns the claude provider.
func New() report.Provider { return provider{} }

func (provider) ID() string   { return "claude" }
func (provider) Detect() bool { return false }
func (provider) Fetch(ctx context.Context) (report.Report, error) {
	return report.Report{}, errors.New("not implemented")
}
