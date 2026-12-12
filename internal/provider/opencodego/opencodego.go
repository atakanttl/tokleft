// Package opencodego implements the opencode-go provider (DESIGN.md §7). STUB — to be replaced.
package opencodego

import (
	"context"
	"errors"

	"github.com/atakanttl/tokleft/internal/report"
)

type provider struct{}

// New returns the opencode-go provider.
func New() report.Provider { return provider{} }

func (provider) ID() string   { return "opencode-go" }
func (provider) Detect() bool { return false }
func (provider) Fetch(ctx context.Context) (report.Report, error) {
	return report.Report{}, errors.New("not implemented")
}
