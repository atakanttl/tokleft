// Package codex implements the codex provider (DESIGN.md §7.3).
package codex

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/atakanttl/tokleft/internal/bin"
	"github.com/atakanttl/tokleft/internal/report"
)

var errAPIKeyMode = errors.New("API key mode — no plan limits")

type provider struct{}

// New returns the codex provider.
func New() report.Provider { return provider{} }

func (provider) ID() string { return "codex" }

func (provider) Detect() bool {
	if _, err := bin.Find("codex"); err == nil {
		return true
	}
	return hasRolloutFile(codexHome())
}

func (provider) Fetch(ctx context.Context) (report.Report, error) {
	now := time.Now().UTC()

	codexBin, lookErr := bin.Find("codex")
	if lookErr == nil {
		rep, err := fetchAppServer(ctx, codexBin, now)
		if err == nil {
			return rep, nil
		}
		if errors.Is(err, errAPIKeyMode) {
			return report.Report{}, err
		}
		// Primary failed or timed out; try session-file fallback.
		if fb, fbErr := fetchSessionFallback(now); fbErr == nil {
			return fb, nil
		}
		return report.Report{}, err
	}

	// codex not on PATH; try session-file fallback.
	if fb, fbErr := fetchSessionFallback(now); fbErr == nil {
		return fb, nil
	}
	return report.Report{}, errors.New("codex not found on PATH and no session cache found")
}

func codexHome() string {
	if dir := os.Getenv("CODEX_HOME"); dir != "" {
		return dir
	}
	home := os.Getenv("HOME")
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".codex")
}

func hasRolloutFile(home string) bool {
	if home == "" {
		return false
	}
	sessionsDir := filepath.Join(home, "sessions")
	found := false
	_ = filepath.WalkDir(sessionsDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() && isRolloutFile(d.Name()) {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found
}

func isRolloutFile(name string) bool {
	return strings.HasPrefix(name, "rollout-") && strings.HasSuffix(name, ".jsonl")
}

// --- Primary: codex app-server ---

type rpcMessage struct {
	ID     *int            `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResult struct {
	RateLimits            *rateLimitGroup            `json:"rateLimits"`
	RateLimitsByLimitID   map[string]*rateLimitGroup `json:"rateLimitsByLimitId"`
	RateLimitResetCredits *resetCredits              `json:"rateLimitResetCredits"`
}

type rateLimitGroup struct {
	LimitID              string       `json:"limitId"`
	LimitName            *string      `json:"limitName"`
	Primary              *rateWindow  `json:"primary"`
	Secondary            *rateWindow  `json:"secondary"`
	Credits              *creditsInfo `json:"credits"`
	PlanType             string       `json:"planType"`
	RateLimitReachedType *string      `json:"rateLimitReachedType"`
}

type rateWindow struct {
	UsedPercent        *float64 `json:"usedPercent"`
	WindowDurationMins *int     `json:"windowDurationMins"`
	ResetsAt           *int64   `json:"resetsAt"`
}

type creditsInfo struct {
	HasCredits bool   `json:"hasCredits"`
	Unlimited  bool   `json:"unlimited"`
	Balance    string `json:"balance"`
}

type resetCredits struct {
	AvailableCount int `json:"availableCount"`
}

func fetchAppServer(ctx context.Context, codexBin string, now time.Time) (report.Report, error) {
	cmd := exec.CommandContext(ctx, codexBin, "app-server")

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return report.Report{}, fmt.Errorf("codex app-server stdin: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return report.Report{}, fmt.Errorf("codex app-server stdout: %w", err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		return report.Report{}, fmt.Errorf("codex app-server start: %w", err)
	}

	var cleanupOnce sync.Once
	cleanup := func() {
		cleanupOnce.Do(func() {
			_ = stdin.Close()
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			_ = cmd.Wait()
		})
	}
	defer cleanup()

	requests := []string{
		`{"id":1,"method":"initialize","params":{"clientInfo":{"name":"tokleft","version":"0.1.0"}}}`,
		`{"method":"initialized","params":{}}`,
		`{"id":2,"method":"account/rateLimits/read","params":null}`,
	}
	for _, req := range requests {
		if _, err := io.WriteString(stdin, req+"\n"); err != nil {
			return report.Report{}, fmt.Errorf("codex app-server write: %w", err)
		}
	}

	reader := bufio.NewReader(stdout)
	for {
		line, err := reader.ReadBytes('\n')
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			var msg rpcMessage
			if jsonErr := json.Unmarshal(trimmed, &msg); jsonErr == nil && msg.ID != nil && *msg.ID == 2 {
				report.Debug("codex", "app-server", trimmed)
				if msg.Error != nil {
					if msg.Error.Message != "" {
						return report.Report{}, fmt.Errorf("codex app-server: %s", msg.Error.Message)
					}
					return report.Report{}, fmt.Errorf("codex app-server error %d", msg.Error.Code)
				}
				return parseRPCResult(msg.Result, now)
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				return report.Report{}, fmt.Errorf("codex app-server timed out: %w", ctx.Err())
			}
			if err == io.EOF {
				cleanup()
				errMsg := strings.TrimSpace(stderr.String())
				if errMsg != "" {
					return report.Report{}, fmt.Errorf("codex app-server exited: %s", errMsg)
				}
				return report.Report{}, errors.New("codex app-server exited without response")
			}
			return report.Report{}, fmt.Errorf("codex app-server read: %w", err)
		}
	}
}

func parseRPCResult(raw []byte, now time.Time) (report.Report, error) {
	if len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return report.Report{}, errAPIKeyMode
	}

	var res rpcResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return report.Report{}, fmt.Errorf("codex parse error: %w", err)
	}

	type keyedGroup struct {
		id    string
		group *rateLimitGroup
	}

	var groups []keyedGroup
	if len(res.RateLimitsByLimitID) > 0 {
		keys := make([]string, 0, len(res.RateLimitsByLimitID))
		for k, g := range res.RateLimitsByLimitID {
			if g != nil {
				keys = append(keys, k)
			}
		}
		sort.Slice(keys, func(i, j int) bool {
			if keys[i] == "codex" {
				return true
			}
			if keys[j] == "codex" {
				return false
			}
			return keys[i] < keys[j]
		})
		for _, k := range keys {
			groups = append(groups, keyedGroup{id: k, group: res.RateLimitsByLimitID[k]})
		}
	} else if res.RateLimits != nil {
		id := res.RateLimits.LimitID
		if id == "" {
			id = "codex"
		}
		groups = append(groups, keyedGroup{id: id, group: res.RateLimits})
	}

	if len(groups) == 0 {
		return report.Report{}, errAPIKeyMode
	}

	rep := report.Report{
		Provider:  "codex",
		Source:    report.SourceLive,
		FetchedAt: now,
		Stale:     false,
	}

	onlyCodex := len(groups) == 1 && (groups[0].id == "codex" || groups[0].group.LimitID == "codex")
	seenNotes := make(map[string]bool)
	addNote := func(n string) {
		if n != "" && !seenNotes[n] {
			seenNotes[n] = true
			rep.Notes = append(rep.Notes, n)
		}
	}

	for _, kg := range groups {
		g := kg.group
		if rep.Plan == "" && g.PlanType != "" {
			rep.Plan = g.PlanType
		}

		groupLabel := resolveGroupLabel(kg.id, g.LimitID, g.LimitName, onlyCodex)
		limited := g.RateLimitReachedType != nil

		for _, w := range []*rateWindow{g.Primary, g.Secondary} {
			if w == nil || w.UsedPercent == nil || w.WindowDurationMins == nil {
				continue
			}
			kind := report.KindFromMinutes(*w.WindowDurationMins)
			var resetsAt *time.Time
			if w.ResetsAt != nil && *w.ResetsAt > 0 {
				t := time.Unix(*w.ResetsAt, 0).UTC()
				resetsAt = &t
			}
			rep.Windows = append(rep.Windows, report.NewWindow(groupLabel, kind, *w.UsedPercent, resetsAt, limited))
		}

		if g.Credits != nil && g.Credits.HasCredits {
			addNote(fmt.Sprintf("credits: %s", g.Credits.Balance))
		}
	}

	if len(rep.Windows) == 0 {
		return report.Report{}, errAPIKeyMode
	}

	if res.RateLimitResetCredits != nil && res.RateLimitResetCredits.AvailableCount > 0 {
		n := res.RateLimitResetCredits.AvailableCount
		if n == 1 {
			addNote("1 free limit reset available")
		} else {
			addNote(fmt.Sprintf("%d free limit resets available", n))
		}
	}

	return rep, nil
}

func resolveGroupLabel(mapKey, limitID string, limitName *string, onlyCodex bool) string {
	id := limitID
	if id == "" {
		id = mapKey
	}
	if limitName != nil && *limitName != "" {
		if onlyCodex && id == "codex" {
			return ""
		}
		return *limitName
	}
	if onlyCodex && id == "codex" {
		return ""
	}
	return id
}

// --- Fallback: $CODEX_HOME/sessions/**/rollout-*.jsonl ---

type rolloutLine struct {
	Timestamp string `json:"timestamp"`
	Payload   struct {
		Type       string          `json:"type"`
		RateLimits *snakeRateLimit `json:"rate_limits"`
	} `json:"payload"`
}

type snakeRateLimit struct {
	LimitID              string           `json:"limit_id"`
	LimitName            *string          `json:"limit_name"`
	Primary              *snakeRateWindow `json:"primary"`
	Secondary            *snakeRateWindow `json:"secondary"`
	Credits              *creditsInfo     `json:"credits"`
	PlanType             string           `json:"plan_type"`
	RateLimitReachedType *string          `json:"rate_limit_reached_type"`
}

type snakeRateWindow struct {
	UsedPercent   *float64 `json:"used_percent"`
	WindowMinutes *int     `json:"window_minutes"`
	ResetsAt      *int64   `json:"resets_at"`
}

type fileMtime struct {
	path  string
	mtime time.Time
}

func fetchSessionFallback(now time.Time) (report.Report, error) {
	home := codexHome()
	if home == "" {
		return report.Report{}, errors.New("no CODEX_HOME or HOME")
	}
	sessionsDir := filepath.Join(home, "sessions")

	var files []fileMtime
	_ = filepath.WalkDir(sessionsDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !isRolloutFile(d.Name()) {
			return nil
		}
		if info, infoErr := d.Info(); infoErr == nil {
			files = append(files, fileMtime{path: path, mtime: info.ModTime()})
		}
		return nil
	})

	if len(files) == 0 {
		return report.Report{}, errors.New("no codex session files found")
	}

	sort.Slice(files, func(i, j int) bool {
		return files[i].mtime.After(files[j].mtime)
	})

	for _, f := range files {
		rawLine, parsed, err := findLastRateLimitLine(f.path)
		if err != nil || parsed == nil || parsed.Payload.RateLimits == nil {
			continue
		}
		report.Debug("codex", "session-fallback", rawLine)
		return buildFallbackReport(parsed, f.mtime, now)
	}

	return report.Report{}, errors.New("no rate_limits found in codex session files")
}

func findLastRateLimitLine(path string) ([]byte, *rolloutLine, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	size := info.Size()
	if size == 0 {
		return nil, nil, io.EOF
	}

	const chunkSize = 64 * 1024
	var tail []byte
	offset := size

	for offset > 0 {
		readSize := int64(chunkSize)
		if offset < readSize {
			readSize = offset
		}
		offset -= readSize

		buf := make([]byte, readSize)
		if _, err := f.ReadAt(buf, offset); err != nil && err != io.EOF {
			return nil, nil, err
		}

		chunk := append(buf, tail...)
		// If offset > 0, the first line in chunk may be partial; keep it as tail for the next iteration.
		firstNewline := -1
		if offset > 0 {
			firstNewline = bytes.IndexByte(chunk, '\n')
			if firstNewline == -1 {
				tail = chunk
				continue
			}
			tail = append([]byte(nil), chunk[:firstNewline]...)
			chunk = chunk[firstNewline+1:]
		} else {
			tail = nil
		}

		if raw, rl := scanLinesReverse(chunk); rl != nil {
			return raw, rl, nil
		}
	}

	if len(tail) > 0 {
		if raw, rl := scanLinesReverse(tail); rl != nil {
			return raw, rl, nil
		}
	}

	return nil, nil, errors.New("not found")
}

func scanLinesReverse(data []byte) ([]byte, *rolloutLine) {
	end := len(data)
	for end > 0 {
		start := bytes.LastIndexByte(data[:end], '\n')
		var line []byte
		if start == -1 {
			line = data[:end]
			end = 0
		} else {
			line = data[start+1 : end]
			end = start
		}
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 || !bytes.Contains(trimmed, []byte(`"rate_limits"`)) {
			continue
		}
		var rl rolloutLine
		if err := json.Unmarshal(trimmed, &rl); err == nil && rl.Payload.RateLimits != nil {
			return trimmed, &rl
		}
	}
	return nil, nil
}

func buildFallbackReport(rl *rolloutLine, mtime, now time.Time) (report.Report, error) {
	g := rl.Payload.RateLimits
	if g == nil {
		return report.Report{}, errors.New("missing rate_limits")
	}

	fetchedAt := mtime.UTC()
	if rl.Timestamp != "" {
		if t, err := time.Parse(time.RFC3339Nano, rl.Timestamp); err == nil {
			fetchedAt = t.UTC()
		} else if t, err := time.Parse(time.RFC3339, rl.Timestamp); err == nil {
			fetchedAt = t.UTC()
		}
	}

	rep := report.Report{
		Provider:  "codex",
		Plan:      g.PlanType,
		Source:    report.SourceCache,
		FetchedAt: fetchedAt,
		Stale:     true,
	}

	id := g.LimitID
	if id == "" {
		id = "codex"
	}
	groupLabel := resolveGroupLabel(id, g.LimitID, g.LimitName, id == "codex")
	limited := g.RateLimitReachedType != nil

	resetNoteAdded := false
	for _, w := range []*snakeRateWindow{g.Primary, g.Secondary} {
		if w == nil || w.UsedPercent == nil || w.WindowMinutes == nil {
			continue
		}
		kind := report.KindFromMinutes(*w.WindowMinutes)
		usedPct := *w.UsedPercent
		var resetsAt *time.Time
		winLimited := limited

		if w.ResetsAt != nil && *w.ResetsAt > 0 {
			t := time.Unix(*w.ResetsAt, 0).UTC()
			if t.Before(now) || t.Equal(now) {
				usedPct = 0
				resetsAt = nil
				winLimited = false
				if !resetNoteAdded {
					rep.Notes = append(rep.Notes, "reset since last seen")
					resetNoteAdded = true
				}
			} else {
				resetsAt = &t
			}
		}

		rep.Windows = append(rep.Windows, report.NewWindow(groupLabel, kind, usedPct, resetsAt, winLimited))
	}

	if len(rep.Windows) == 0 {
		return report.Report{}, errors.New("no windows in codex session cache")
	}

	if g.Credits != nil && g.Credits.HasCredits {
		rep.Notes = append(rep.Notes, fmt.Sprintf("credits: %s", g.Credits.Balance))
	}

	return rep, nil
}
