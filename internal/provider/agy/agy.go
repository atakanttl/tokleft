// Package agy implements the agy provider (DESIGN.md §7). STUB — to be replaced.
package agy

import (
	"context"
	"errors"

	"github.com/atakanttl/tokleft/internal/report"
)

type provider struct{}

// New returns the agy provider.
func New() report.Provider { return provider{} }

func (provider) ID() string   { return "agy" }
func (provider) Detect() bool { return false }
func (provider) Fetch(ctx context.Context) (report.Report, error) {
	return report.Report{}, errors.New("not implemented")
}
