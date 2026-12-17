// Package render formats normalized provider reports as a table, one-line status, or JSON.
package render

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/atakanttl/tokleft/internal/report"
)

// Mode selects the output format.
type Mode int

const (
	ModeTable Mode = iota
	ModeLine
	ModeJSON
)

// Options configures rendering.
type Options struct {
	Mode    Mode
	Verbose bool
	Color   bool
	Now     func() time.Time
}

const (
	ansiReset  = "\033[0m"
	ansiRed    = "\033[31m"
	ansiYellow = "\033[33m"
	ansiDim    = "\033[2m"
)

var partialBlocks = [...]rune{' ', '▏', '▎', '▍', '▌', '▋', '▊', '▉'}

// Render writes reports to w according to opts.
func Render(w io.Writer, reports []report.Report, opts Options) error {
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn()

	sorted := sortReports(reports)

	switch opts.Mode {
	case ModeJSON:
		return renderJSON(w, sorted)
	case ModeLine:
		return renderLine(w, sorted, opts.Color, now)
	default:
		return renderTable(w, sorted, opts.Verbose, opts.Color, now)
	}
}

func sortReports(reports []report.Report) []report.Report {
	out := make([]report.Report, len(reports))
	copy(out, reports)
	sort.SliceStable(out, func(i, j int) bool {
		return providerRank(out[i].Provider) < providerRank(out[j].Provider)
	})
	return out
}

func providerRank(id string) int {
	switch id {
	case "agy":
		return 0
	case "claude":
		return 1
	case "codex":
		return 2
	case "opencode-go":
		return 3
	default:
		return 4
	}
}

func kindRank(kind string) int {
	switch kind {
	case report.Kind5h:
		return 0
	case report.KindWeekly:
		return 1
	case report.KindMonthly:
		return 2
	default:
		return 3
	}
}

type displayWindow struct {
	label  string
	window report.Window
}

// collapseWindows selects the tightest window per kind.
// Tie-break: lower LeftPct -> Limited -> ResetsAt != nil -> first listed.
// Group tag is omitted if every window in the kind has the same LeftPct and Limited state.
func collapseWindows(windows []report.Window) []displayWindow {
	if len(windows) == 0 {
		return nil
	}

	type bucket struct {
		kind string
		ws   []report.Window
	}
	var buckets []bucket
	idxByKind := make(map[string]int)

	for _, w := range windows {
		if idx, ok := idxByKind[w.Kind]; ok {
			buckets[idx].ws = append(buckets[idx].ws, w)
		} else {
			idxByKind[w.Kind] = len(buckets)
			buckets = append(buckets, bucket{kind: w.Kind, ws: []report.Window{w}})
		}
	}

	sort.SliceStable(buckets, func(i, j int) bool {
		return kindRank(buckets[i].kind) < kindRank(buckets[j].kind)
	})

	out := make([]displayWindow, 0, len(buckets))
	for _, b := range buckets {
		best := b.ws[0]
		allEqual := true
		for _, cand := range b.ws[1:] {
			if cand.LeftPct != b.ws[0].LeftPct || cand.Limited != b.ws[0].Limited {
				allEqual = false
			}
			if isTighter(cand, best) {
				best = cand
			}
		}
		label := best.Kind
		if !allEqual && best.Group != "" {
			label = fmt.Sprintf("%s (%s)", best.Kind, best.Group)
		}
		out = append(out, displayWindow{label: label, window: best})
	}
	return out
}

func isTighter(cand, best report.Window) bool {
	if cand.LeftPct != best.LeftPct {
		return cand.LeftPct < best.LeftPct
	}
	if cand.Limited != best.Limited {
		return cand.Limited
	}
	if (cand.ResetsAt != nil) != (best.ResetsAt != nil) {
		return cand.ResetsAt != nil
	}
	return false
}

func expandWindows(windows []report.Window) []displayWindow {
	if len(windows) == 0 {
		return nil
	}

	type groupBucket struct {
		ws []report.Window
	}
	var groups []groupBucket
	idxByGroup := make(map[string]int)

	for _, w := range windows {
		if idx, ok := idxByGroup[w.Group]; ok {
			groups[idx].ws = append(groups[idx].ws, w)
		} else {
			idxByGroup[w.Group] = len(groups)
			groups = append(groups, groupBucket{ws: []report.Window{w}})
		}
	}

	out := make([]displayWindow, 0, len(windows))
	for _, g := range groups {
		sort.SliceStable(g.ws, func(i, j int) bool {
			return kindRank(g.ws[i].Kind) < kindRank(g.ws[j].Kind)
		})
		for _, w := range g.ws {
			label := w.Kind
			if w.Group != "" {
				label = fmt.Sprintf("%s · %s", w.Group, w.Kind)
			}
			out = append(out, displayWindow{label: label, window: w})
		}
	}
	return out
}

func renderJSON(w io.Writer, reports []report.Report) error {
	if reports == nil {
		reports = []report.Report{}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(reports)
}

func renderTable(w io.Writer, reports []report.Report, verbose, color bool, now time.Time) error {
	if len(reports) == 0 {
		return nil
	}

	type prepared struct {
		report  report.Report
		windows []displayWindow
	}

	preps := make([]prepared, len(reports))
	maxTool := 11 // "opencode-go"
	maxWin := 19  // "Claude/GPT · weekly"

	for i, r := range reports {
		if n := utf8.RuneCountInString(r.Provider); n > maxTool {
			maxTool = n
		}
		var dws []displayWindow
		if r.Error == "" {
			if verbose {
				dws = expandWindows(r.Windows)
			} else {
				dws = collapseWindows(r.Windows)
			}
			for _, dw := range dws {
				if n := utf8.RuneCountInString(dw.label); n > maxWin {
					maxWin = n
				}
			}
		}
		preps[i] = prepared{report: r, windows: dws}
	}

	toolColW := maxTool + 2
	winColW := maxWin + 2
	const leftColW = 18 // 10-char bar + " " + "100%" (15) + 3 spaces

	var b strings.Builder
	b.WriteString(padRight("TOOL", toolColW))
	b.WriteString(padRight("WINDOW", winColW))
	b.WriteString(padRight("LEFT", leftColW))
	b.WriteString("RESETS\n")

	for _, p := range preps {
		r := p.report
		if r.Error != "" {
			b.WriteString(padRight(r.Provider, toolColW))
			b.WriteString(colorize(r.Error, ansiRed, color))
			b.WriteByte('\n')
			for _, note := range r.Notes {
				b.WriteString(strings.Repeat(" ", toolColW))
				b.WriteString(colorize("↳ "+note, ansiDim, color))
				b.WriteByte('\n')
			}
			continue
		}

		if len(p.windows) == 0 {
			b.WriteString(padRight(r.Provider, toolColW))
			b.WriteString("—")
			if r.Stale {
				b.WriteString("  ")
				b.WriteString(colorize(formatCachedSuffix(now, r.FetchedAt), ansiDim, color))
			}
			b.WriteByte('\n')
			for _, note := range r.Notes {
				b.WriteString(strings.Repeat(" ", toolColW))
				b.WriteString(colorize("↳ "+note, ansiDim, color))
				b.WriteByte('\n')
			}
			continue
		}

		for idx, dw := range p.windows {
			if idx == 0 {
				b.WriteString(padRight(r.Provider, toolColW))
			} else {
				b.WriteString(strings.Repeat(" ", toolColW))
			}
			b.WriteString(padRight(dw.label, winColW))

			leftCell := fmt.Sprintf("%s %3d%%", renderBar(dw.window.LeftPct), int(math.Round(dw.window.LeftPct)))
			b.WriteString(colorize(leftCell, windowColor(dw.window), color))
			b.WriteString("   ")

			b.WriteString(formatReset(dw.window.ResetsAt, now))
			if idx == 0 && r.Stale {
				b.WriteString("  ")
				b.WriteString(colorize(formatCachedSuffix(now, r.FetchedAt), ansiDim, color))
			}
			b.WriteByte('\n')
		}

		for _, note := range r.Notes {
			b.WriteString(strings.Repeat(" ", toolColW))
			b.WriteString(colorize("↳ "+note, ansiDim, color))
			b.WriteByte('\n')
		}
	}

	_, err := io.WriteString(w, b.String())
	return err
}

func renderLine(w io.Writer, reports []report.Report, color bool, now time.Time) error {
	if len(reports) == 0 {
		return nil
	}

	parts := make([]string, 0, len(reports))
	for _, r := range reports {
		name := r.Provider
		if name == "opencode-go" {
			name = "go"
		}
		if r.Error != "" {
			parts = append(parts, name+" "+colorize("err", ansiRed, color))
			continue
		}

		dws := collapseWindows(r.Windows)
		var w5h, wWk *displayWindow
		for i := range dws {
			switch dws[i].window.Kind {
			case report.Kind5h:
				w5h = &dws[i]
			case report.KindWeekly:
				wWk = &dws[i]
			}
		}
		parts = append(parts, fmt.Sprintf("%s 5h %s wk %s",
			name,
			formatLineVal(w5h, r.Stale, color, now),
			formatLineVal(wWk, r.Stale, color, now),
		))
	}

	_, err := io.WriteString(w, strings.Join(parts, " │ ")+"\n")
	return err
}

func formatLineVal(dw *displayWindow, stale, color bool, now time.Time) string {
	if dw == nil {
		return "–"
	}
	w := dw.window
	val := fmt.Sprintf("%d%%", int(math.Round(w.LeftPct)))
	if stale {
		val = "~" + val
	}
	if w.Limited && !color {
		val += "!"
	}

	var meta []string
	if dw.label != w.Kind && w.Group != "" {
		if tag := shortGroupTag(w.Group); tag != "" {
			meta = append(meta, tag)
		}
	}
	if (w.Limited || w.LeftPct < 15) && w.ResetsAt != nil {
		meta = append(meta, formatShortReset(w.ResetsAt, now))
	}
	if len(meta) > 0 {
		val += "(" + strings.Join(meta, ",") + ")"
	}

	if w.Limited {
		if color {
			return ansiRed + val + ansiReset
		}
		return val
	}
	return colorize(val, windowColor(w), color)
}

func shortGroupTag(group string) string {
	r, _ := utf8.DecodeRuneInString(strings.TrimSpace(group))
	if r == utf8.RuneError {
		return ""
	}
	return strings.ToUpper(string(r))
}

func formatShortReset(resetsAt *time.Time, now time.Time) string {
	if resetsAt == nil {
		return ""
	}
	d := resetsAt.Sub(now)
	if d <= 0 {
		return "now"
	}
	if d < time.Minute {
		return "<1m"
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	if d < 24*time.Hour {
		h := int(d.Hours())
		m := int(d.Minutes()) % 60
		if m == 0 {
			return fmt.Sprintf("%dh", h)
		}
		return fmt.Sprintf("%dh%dm", h, m)
	}
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	if hours == 0 {
		return fmt.Sprintf("%dd", days)
	}
	return fmt.Sprintf("%dd%dh", days, hours)
}

func renderBar(leftPct float64) string {
	if leftPct < 0 {
		leftPct = 0
	}
	if leftPct > 100 {
		leftPct = 100
	}
	eighths := int(math.Round(leftPct * 0.8))
	full := eighths / 8
	rem := eighths % 8

	var b strings.Builder
	b.Grow(30)
	for range full {
		b.WriteRune('█')
	}
	if full < 10 {
		dots := 10 - full
		if rem > 0 {
			b.WriteRune(partialBlocks[rem])
			dots--
		}
		for range dots {
			b.WriteRune('·')
		}
	}
	return b.String()
}

func windowColor(w report.Window) string {
	if w.Limited || w.UsedPct >= 90 {
		return ansiRed
	}
	if w.UsedPct >= 75 {
		return ansiYellow
	}
	return ""
}

func colorize(s, code string, enabled bool) string {
	if !enabled || code == "" {
		return s
	}
	return code + s + ansiReset
}

func formatReset(resetsAt *time.Time, now time.Time) string {
	if resetsAt == nil {
		return "—"
	}
	d := resetsAt.Sub(now)
	if d <= 0 {
		return "now"
	}
	if d < time.Minute {
		return "in <1m"
	}
	if d < 24*time.Hour {
		h := int(d.Hours())
		m := int(d.Minutes()) % 60
		if h > 0 {
			return fmt.Sprintf("in %dh %dm", h, m)
		}
		return fmt.Sprintf("in %dm", m)
	}
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	return fmt.Sprintf("in %dd %dh", days, hours)
}

func formatCachedSuffix(now, fetchedAt time.Time) string {
	if fetchedAt.IsZero() {
		return "(cached)"
	}
	d := now.Sub(fetchedAt)
	if d < time.Minute {
		return "(cached <1m ago)"
	}
	if d < time.Hour {
		return fmt.Sprintf("(cached %dm ago)", int(d.Minutes()))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("(cached %dh ago)", int(d.Hours()))
	}
	return fmt.Sprintf("(cached %dd ago)", int(d.Hours()/24))
}

func padRight(s string, width int) string {
	n := utf8.RuneCountInString(s)
	if n >= width {
		return s
	}
	return s + strings.Repeat(" ", width-n)
}
