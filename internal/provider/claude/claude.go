// Package claude implements the claude provider (DESIGN.md §7.2).
package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/atakanttl/tokleft/internal/bin"
	"github.com/atakanttl/tokleft/internal/report"
)

const (
	defaultBaseURL = "https://api.anthropic.com"
	usagePath      = "/api/oauth/usage"
	betaHeader     = "oauth-2025-04-20"
	keychainSvc    = "Claude Code-credentials"
)

type provider struct{}

// New returns the claude provider.
func New() report.Provider { return provider{} }

func (provider) ID() string { return "claude" }

func (provider) Detect() bool {
	if p := credentialsPath(); p != "" {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	if p := claudeJSONPath(); p != "" {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	if _, err := bin.Find("claude"); err == nil {
		return true
	}
	return false
}

func (provider) Fetch(ctx context.Context) (report.Report, error) {
	meta := readClaudeJSON()

	tok, expired, found := lookupToken(ctx)
	if !found {
		if os.Getenv("ANTHROPIC_API_KEY") != "" {
			return report.Report{}, errors.New("no subscription login (API key mode has no plan limits)")
		}
		return report.Report{}, errors.New("not logged in — run 'claude'")
	}
	if expired {
		return fallbackFromCache(meta, true, errors.New("token expired — open Claude Code to refresh"))
	}

	raw, status, err := fetchUsage(ctx, tok.AccessToken)
	if err != nil {
		return fallbackFromCache(meta, false, err)
	}

	switch {
	case status == http.StatusOK:
		report.Debug("claude", "usage", raw)
		rep, err := parseUsage(raw)
		if err != nil {
			return report.Report{}, err
		}
		rep.Plan = meta.Plan
		rep.Source = report.SourceLive
		rep.FetchedAt = time.Now()
		rep.Stale = false
		return rep, nil

	case status == http.StatusUnauthorized:
		return fallbackFromCache(meta, true, errors.New("token expired — open Claude Code to refresh"))

	case status == http.StatusTooManyRequests || (status >= 500 && status <= 599):
		return fallbackFromCache(meta, false, fmt.Errorf("claude API returned HTTP %d", status))

	default:
		return report.Report{}, fmt.Errorf("claude API returned HTTP %d", status)
	}
}

func fallbackFromCache(meta claudeMeta, authExpired bool, cause error) (report.Report, error) {
	if len(meta.CachedUtilization) == 0 {
		return report.Report{}, cause
	}
	report.Debug("claude", "cache", meta.CachedUtilization)
	rep, err := parseUsage(meta.CachedUtilization)
	if err != nil {
		return report.Report{}, cause
	}
	rep.Plan = meta.Plan
	rep.Source = report.SourceCache
	rep.Stale = true
	if meta.FetchedAtMs > 0 {
		rep.FetchedAt = time.UnixMilli(meta.FetchedAtMs)
	} else {
		rep.FetchedAt = time.Now()
	}
	if authExpired {
		rep.Notes = append(rep.Notes, "open Claude Code to refresh")
	}
	return rep, nil
}

// --- paths ---

func homeDir() string {
	if h := os.Getenv("HOME"); h != "" {
		return h
	}
	h, _ := os.UserHomeDir()
	return h
}

func credentialsPath() string {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return filepath.Join(dir, ".credentials.json")
	}
	h := homeDir()
	if h == "" {
		return ""
	}
	return filepath.Join(h, ".claude", ".credentials.json")
}

func claudeJSONPath() string {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		p := filepath.Join(dir, ".claude.json")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	h := homeDir()
	if h == "" {
		return ""
	}
	return filepath.Join(h, ".claude.json")
}

func baseURL() string {
	if u := strings.TrimSpace(os.Getenv("TOKLEFT_CLAUDE_URL")); u != "" {
		return strings.TrimRight(u, "/")
	}
	return defaultBaseURL
}

// --- token lookup ---

type oauthToken struct {
	AccessToken string `json:"accessToken"`
	ExpiresAt   int64  `json:"expiresAt"` // unix ms
}

type credentialsFile struct {
	ClaudeAiOauth *oauthToken `json:"claudeAiOauth"`
}

func lookupToken(ctx context.Context) (best oauthToken, allExpired bool, found bool) {
	nowMs := time.Now().UnixMilli()
	var candidates []oauthToken

	if p := credentialsPath(); p != "" {
		if data, err := os.ReadFile(p); err == nil {
			var cf credentialsFile
			if json.Unmarshal(data, &cf) == nil && cf.ClaudeAiOauth != nil && cf.ClaudeAiOauth.AccessToken != "" {
				candidates = append(candidates, *cf.ClaudeAiOauth)
			}
		}
	}

	if runtime.GOOS == "darwin" {
		if tok, ok := lookupKeychain(ctx); ok {
			candidates = append(candidates, tok)
		}
	}

	if len(candidates) == 0 {
		return oauthToken{}, false, false
	}

	hasValid := false
	for _, c := range candidates {
		if c.ExpiresAt > 0 && c.ExpiresAt <= nowMs {
			continue
		}
		if !hasValid || c.ExpiresAt > best.ExpiresAt {
			best = c
			hasValid = true
		}
	}
	if !hasValid {
		return oauthToken{}, true, true
	}
	return best, false, true
}

func lookupKeychain(ctx context.Context) (oauthToken, bool) {
	cmd := exec.CommandContext(ctx, "security", "find-generic-password", "-s", keychainSvc, "-w")
	out, err := cmd.Output()
	if err != nil {
		return oauthToken{}, false
	}
	var cf credentialsFile
	if json.Unmarshal(out, &cf) != nil || cf.ClaudeAiOauth == nil || cf.ClaudeAiOauth.AccessToken == "" {
		return oauthToken{}, false
	}
	return *cf.ClaudeAiOauth, true
}

// --- HTTP ---

func fetchUsage(ctx context.Context, accessToken string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL()+usagePath, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("anthropic-beta", betaHeader)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	return body, resp.StatusCode, nil
}

// --- .claude.json metadata & cache ---

type claudeMeta struct {
	Plan              string
	FetchedAtMs       int64
	CachedUtilization json.RawMessage
}

type claudeJSONFile struct {
	OAuthAccount *struct {
		OrganizationRateLimitTier string `json:"organizationRateLimitTier"`
	} `json:"oauthAccount"`
	CachedUsageUtilization *struct {
		FetchedAtMs int64           `json:"fetchedAtMs"`
		Utilization json.RawMessage `json:"utilization"`
	} `json:"cachedUsageUtilization"`
}

func readClaudeJSON() claudeMeta {
	p := claudeJSONPath()
	if p == "" {
		return claudeMeta{}
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return claudeMeta{}
	}
	var cj claudeJSONFile
	if json.Unmarshal(data, &cj) != nil {
		return claudeMeta{}
	}
	var meta claudeMeta
	if cj.OAuthAccount != nil {
		meta.Plan = cj.OAuthAccount.OrganizationRateLimitTier
	}
	if cj.CachedUsageUtilization != nil {
		meta.FetchedAtMs = cj.CachedUsageUtilization.FetchedAtMs
		meta.CachedUtilization = cj.CachedUsageUtilization.Utilization
	}
	return meta
}

// --- usage parsing ---

type usageResponse struct {
	Limits         []limitItem  `json:"limits"`
	FiveHour       *legacyLimit `json:"five_hour"`
	SevenDay       *legacyLimit `json:"seven_day"`
	SevenDayOpus   *legacyLimit `json:"seven_day_opus"`
	SevenDaySonnet *legacyLimit `json:"seven_day_sonnet"`
	ExtraUsage     *extraUsage  `json:"extra_usage"`
}

type limitItem struct {
	Kind           string   `json:"kind"`
	Group          string   `json:"group"`
	Percent        *float64 `json:"percent"`
	PercentPrecise *float64 `json:"percent_precise"`
	Severity       string   `json:"severity"`
	ResetsAt       *string  `json:"resets_at"`
	Scope          *string  `json:"scope"`
}

type legacyLimit struct {
	Utilization        *float64 `json:"utilization"`
	UtilizationPrecise *float64 `json:"utilization_precise"`
	ResetsAt           *string  `json:"resets_at"`
}

type extraUsage struct {
	IsEnabled    bool     `json:"is_enabled"`
	MonthlyLimit *float64 `json:"monthly_limit"`
	UsedCredits  *float64 `json:"used_credits"`
	Currency     *string  `json:"currency"`
}

func parseUsage(raw []byte) (report.Report, error) {
	var u usageResponse
	if err := json.Unmarshal(raw, &u); err != nil {
		return report.Report{}, fmt.Errorf("failed to parse claude usage: %w", err)
	}

	rep := report.Report{
		Provider: "claude",
	}

	if len(u.Limits) > 0 {
		for _, item := range u.Limits {
			pct, ok := pickFloat(item.PercentPrecise, item.Percent)
			if !ok {
				continue
			}
			kind, group := mapLimitKind(item.Kind, item.Scope)
			limited := item.Severity == "limited" || pct >= 100
			resetsAt := parseResetTime(item.ResetsAt)
			rep.Windows = append(rep.Windows, report.NewWindow(group, kind, pct, resetsAt, limited))
		}
	} else {
		legacy := []struct {
			lim   *legacyLimit
			kind  string
			group string
		}{
			{u.FiveHour, report.Kind5h, ""},
			{u.SevenDay, report.KindWeekly, ""},
			{u.SevenDayOpus, report.KindWeekly, "opus"},
			{u.SevenDaySonnet, report.KindWeekly, "sonnet"},
		}
		for _, entry := range legacy {
			if entry.lim == nil {
				continue
			}
			pct, ok := pickFloat(entry.lim.UtilizationPrecise, entry.lim.Utilization)
			if !ok {
				continue
			}
			resetsAt := parseResetTime(entry.lim.ResetsAt)
			rep.Windows = append(rep.Windows, report.NewWindow(entry.group, entry.kind, pct, resetsAt, pct >= 100))
		}
	}

	if u.ExtraUsage != nil && u.ExtraUsage.IsEnabled {
		rep.Notes = append(rep.Notes, formatExtraUsageNote(u.ExtraUsage))
	}

	return rep, nil
}

func mapLimitKind(kind string, scope *string) (mappedKind, group string) {
	switch kind {
	case "session":
		return report.Kind5h, ""
	case "weekly_all":
		return report.KindWeekly, ""
	default:
		if scope != nil && *scope != "" {
			return report.KindWeekly, *scope
		}
		return report.KindWeekly, kind
	}
}

func pickFloat(primary, fallback *float64) (float64, bool) {
	if primary != nil {
		return *primary, true
	}
	if fallback != nil {
		return *fallback, true
	}
	return 0, false
}

func parseResetTime(s *string) *time.Time {
	if s == nil || *s == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, *s)
	if err != nil {
		return nil
	}
	return report.TimePtr(t)
}

func formatExtraUsageNote(eu *extraUsage) string {
	cur := ""
	if eu.Currency != nil && *eu.Currency != "" {
		cur = " " + *eu.Currency
	}
	if eu.UsedCredits != nil && eu.MonthlyLimit != nil {
		return fmt.Sprintf("extra usage: %.2f / %.2f%s", *eu.UsedCredits, *eu.MonthlyLimit, cur)
	}
	if eu.UsedCredits != nil {
		return fmt.Sprintf("extra usage: %.2f%s used", *eu.UsedCredits, cur)
	}
	return "extra usage enabled"
}
