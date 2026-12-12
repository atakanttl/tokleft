// Package agy implements the agy (Antigravity CLI) quota provider (DESIGN.md §7.1).
package agy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/atakanttl/tokleft/internal/bin"
	"github.com/atakanttl/tokleft/internal/report"
)

type provider struct{}

// New returns the agy provider.
func New() report.Provider { return provider{} }

func (provider) ID() string { return "agy" }

func (provider) Detect() bool {
	_, err := bin.Find("agy")
	return err == nil
}

func (provider) Fetch(ctx context.Context) (report.Report, error) {
	agyBin, err := bin.Find("agy")
	if err != nil {
		return report.Report{}, errors.New("agy not found — install the Antigravity CLI")
	}
	cmd := exec.CommandContext(ctx, agyBin, "usage", "--json")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return report.Report{}, ctx.Err()
		}
		if errors.Is(err, exec.ErrNotFound) {
			return report.Report{}, errors.New("not installed")
		}
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return report.Report{}, fmt.Errorf("usage failed: %s", msg)
		}
		return report.Report{}, fmt.Errorf("usage failed: %w", err)
	}

	raw := stdout.Bytes()
	report.Debug("agy", "usage", raw)

	var resp usageResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return report.Report{}, fmt.Errorf("invalid JSON (%s)", msg)
		}
		return report.Report{}, fmt.Errorf("invalid JSON: %w", err)
	}

	if resp.Status != "SUCCESS" {
		if msg := strings.TrimSpace(resp.Response); msg != "" {
			return report.Report{}, errors.New(msg)
		}
		return report.Report{}, fmt.Errorf("status %q", resp.Status)
	}

	var windows []report.Window
	if resp.Command != nil && resp.Command.Data != nil {
		for _, g := range resp.Command.Data.Groups {
			group := shortenGroup(g.Name)
			for _, b := range g.Buckets {
				if b.RemainingFraction == nil || b.Window == "" {
					continue
				}
				frac := *b.RemainingFraction
				usedPct := (1 - frac) * 100
				limited := frac <= 0

				var resetsAt *time.Time
				// When remaining_fraction == 1, the window hasn't started yet;
				// agy may still return a placeholder "now + 5h" reset_time.
				if frac < 1 && b.ResetTime != "" {
					if t, err := time.Parse(time.RFC3339Nano, b.ResetTime); err == nil {
						resetsAt = report.TimePtr(t)
					}
				}

				windows = append(windows, report.NewWindow(group, b.Window, usedPct, resetsAt, limited))
			}
		}
	}

	return report.Report{
		Provider:  "agy",
		Windows:   windows,
		Source:    report.SourceLive,
		FetchedAt: time.Now().UTC(),
	}, nil
}

func shortenGroup(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	switch {
	case strings.HasPrefix(lower, "gemini"):
		return "Gemini"
	case strings.Contains(lower, "claude") && strings.Contains(lower, "gpt"):
		return "Claude/GPT"
	default:
		fields := strings.Fields(name)
		if len(fields) > 0 {
			return fields[0]
		}
		return ""
	}
}

type usageResponse struct {
	Status   string `json:"status"`
	Response string `json:"response"`
	Command  *struct {
		Name string `json:"name"`
		Data *struct {
			Groups []struct {
				Name    string `json:"name"`
				Buckets []struct {
					ID                string   `json:"id"`
					Window            string   `json:"window"`
					RemainingFraction *float64 `json:"remaining_fraction"`
					ResetTime         string   `json:"reset_time"`
				} `json:"buckets"`
			} `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}
