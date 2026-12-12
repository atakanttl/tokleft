// Package opencodego implements the OpenCode Go quota provider (DESIGN.md §7.4).
package opencodego

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/atakanttl/tokleft/internal/bin"
	"github.com/atakanttl/tokleft/internal/report"
)

const (
	defaultBaseURL = "https://opencode.ai/inference/go"
	userAgent      = "tokleft/0.1.0"
	maxBodyBytes   = 1 << 20
)

type provider struct{}

// New returns the opencode-go provider.
func New() report.Provider { return provider{} }

func (provider) ID() string { return "opencode-go" }

func (provider) Detect() bool {
	if strings.TrimSpace(os.Getenv("OPENCODE_API_KEY")) != "" {
		return true
	}
	_, err := bin.Find("opencode")
	return err == nil
}

func (provider) Fetch(ctx context.Context) (report.Report, error) {
	token, err := resolveToken(ctx)
	if err != nil {
		return report.Report{}, err
	}

	baseURL := strings.TrimRight(os.Getenv("TOKLEFT_OPENCODE_URL"), "/")
	if baseURL == "" {
		baseURL = defaultBaseURL
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/v1/usage", nil)
	if err != nil {
		return report.Report{}, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", userAgent)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return report.Report{}, ctx.Err()
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return report.Report{}, err
		}
		return report.Report{}, errors.New("network error — could not reach opencode.ai")
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return report.Report{}, fmt.Errorf("read response: %w", err)
	}
	report.Debug("opencode-go", "usage", body)

	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return report.Report{}, errors.New("not signed in — run 'opencode' and '/connect' OpenCode")
	case http.StatusForbidden:
		return report.Report{}, parseForbiddenError(body)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return report.Report{}, fmt.Errorf("API returned HTTP %d", resp.StatusCode)
	}

	var parsed usageResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return report.Report{}, fmt.Errorf("invalid JSON: %w", err)
	}

	var windows []report.Window
	if parsed.Usage != nil {
		candidates := []struct {
			kind string
			win  *usageWindow
		}{
			{report.Kind5h, parsed.Usage.Rolling},
			{report.KindWeekly, parsed.Usage.Weekly},
			{report.KindMonthly, parsed.Usage.Monthly},
		}
		for _, c := range candidates {
			if c.win == nil || c.win.Percent == nil {
				continue
			}
			pct := *c.win.Percent
			limited := c.win.Status == "rate-limited"

			var resetsAt *time.Time
			// For rolling with percent == 0, hide reset time: per the docs it is
			// always "now + 5h" before the window starts.
			if !(c.kind == report.Kind5h && pct == 0) && c.win.ResetsAt != "" {
				if t, err := time.Parse(time.RFC3339Nano, c.win.ResetsAt); err == nil {
					resetsAt = report.TimePtr(t)
				}
			}

			windows = append(windows, report.NewWindow("", c.kind, pct, resetsAt, limited))
		}
	}

	return report.Report{
		Provider:  "opencode-go",
		Windows:   windows,
		Source:    report.SourceLive,
		FetchedAt: time.Now().UTC(),
	}, nil
}

func resolveToken(ctx context.Context) (string, error) {
	if key := strings.TrimSpace(os.Getenv("OPENCODE_API_KEY")); key != "" {
		return key, nil
	}

	opencodeBin, err := bin.Find("opencode")
	if err != nil {
		return "", errors.New("not signed in — install opencode and /connect OpenCode, or set OPENCODE_API_KEY")
	}
	cmd := exec.CommandContext(ctx, opencodeBin, "auth", "export")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if errors.Is(err, exec.ErrNotFound) {
			return "", errors.New("not signed in — run 'opencode' and '/connect' OpenCode")
		}
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return "", fmt.Errorf("opencode auth export failed: %s", msg)
		}
		return "", fmt.Errorf("opencode auth export failed: %w", err)
	}

	var entries []authEntry
	if err := json.Unmarshal(stdout.Bytes(), &entries); err != nil {
		return "", fmt.Errorf("opencode auth export: invalid JSON: %w", err)
	}

	for _, e := range entries {
		if e.IntegrationID != "opencode" || !e.Active || e.Value == nil {
			continue
		}
		if e.Value.Expires != nil && *e.Value.Expires > 0 {
			if time.Now().After(time.UnixMilli(*e.Value.Expires)) {
				return "", errors.New("token expired — open opencode to refresh")
			}
		}
		token := strings.TrimSpace(e.Value.Access)
		if token == "" {
			token = strings.TrimSpace(e.Value.Key)
		}
		if token != "" {
			return token, nil
		}
	}

	return "", errors.New("not signed in — run 'opencode' and '/connect' OpenCode")
}

func parseForbiddenError(body []byte) error {
	var env struct {
		Type    string `json:"type"`
		Name    string `json:"name"`
		Message string `json:"message"`
		Error   *struct {
			Type    string `json:"type"`
			Name    string `json:"name"`
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &env); err == nil {
		if env.Error != nil && env.Error.Message != "" {
			if env.Error.Type == "EntitlementError" || env.Error.Name == "EntitlementError" || env.Error.Code == "EntitlementError" || strings.Contains(string(body), "EntitlementError") {
				return errors.New(env.Error.Message)
			}
			return fmt.Errorf("forbidden: %s", env.Error.Message)
		}
		if env.Message != "" {
			if env.Type == "EntitlementError" || env.Name == "EntitlementError" || strings.Contains(string(body), "EntitlementError") {
				return errors.New(env.Message)
			}
			return fmt.Errorf("forbidden: %s", env.Message)
		}
	}
	return errors.New("forbidden (HTTP 403)")
}

type authEntry struct {
	IntegrationID string `json:"integrationID"`
	Active        bool   `json:"active"`
	Value         *struct {
		Access  string `json:"access"`
		Key     string `json:"key"`
		Expires *int64 `json:"expires"`
	} `json:"value"`
}

type usageWindow struct {
	Status   string   `json:"status"`
	Percent  *float64 `json:"percent"`
	ResetsAt string   `json:"resetsAt"`
}

type usageResponse struct {
	Usage *struct {
		Rolling *usageWindow `json:"rolling"`
		Weekly  *usageWindow `json:"weekly"`
		Monthly *usageWindow `json:"monthly"`
	} `json:"usage"`
}
