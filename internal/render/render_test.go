package render

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/atakanttl/tokleft/internal/report"
)

func fixedNow() time.Time {
	return time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
}

func sampleReports(now time.Time) []report.Report {
	return []report.Report{
		// Deliberately out of canonical order to verify sorting.
		{
			Provider: "opencode-go",
			Source:   report.SourceLive,
			Windows: []report.Window{
				report.NewWindow("", report.Kind5h, 0, nil, false),
				report.NewWindow("", report.KindWeekly, 19, report.TimePtr(now.Add(24*time.Hour)), false),
				report.NewWindow("", report.KindMonthly, 9, report.TimePtr(now.Add(24*24*time.Hour+13*time.Hour)), false),
			},
		},
		{
			Provider: "codex",
			Plan:     "plus",
			Source:   report.SourceLive,
			Windows: []report.Window{
				report.NewWindow("", report.Kind5h, 25, report.TimePtr(now.Add(2*time.Hour+54*time.Minute)), false),
				report.NewWindow("", report.KindWeekly, 22, report.TimePtr(now.Add(6*24*time.Hour+9*time.Hour)), false),
			},
			Notes: []string{"1 free limit reset available"},
		},
		{
			Provider: "claude",
			Source:   report.SourceLive,
			Windows: []report.Window{
				report.NewWindow("", report.Kind5h, 3, report.TimePtr(now.Add(3*time.Hour+40*time.Minute)), false),
				report.NewWindow("", report.KindWeekly, 51, report.TimePtr(now.Add(3*24*time.Hour+15*time.Hour)), false),
			},
		},
		{
			Provider: "agy",
			Source:   report.SourceLive,
			Windows: []report.Window{
				report.NewWindow("Gemini", report.Kind5h, 0, nil, false),
				report.NewWindow("Gemini", report.KindWeekly, 65, report.TimePtr(now.Add(7*time.Hour+19*time.Minute)), false),
				report.NewWindow("Claude/GPT", report.Kind5h, 0, nil, false),
				report.NewWindow("Claude/GPT", report.KindWeekly, 0, nil, false),
			},
		},
	}
}

func TestRenderTableGolden(t *testing.T) {
	now := fixedNow()
	var buf bytes.Buffer
	err := Render(&buf, sampleReports(now), Options{
		Mode: ModeTable,
		Now:  func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("Render error: %v", err)
	}

	want := strings.Join([]string{
		"TOOL         WINDOW               LEFT              RESETS",
		"agy          5h                   ██████████ 100%   —",
		"             weekly (Gemini)      ███▌······  35%   in 7h 19m",
		"claude       5h                   █████████▊  97%   in 3h 40m",
		"             weekly               ████▉·····  49%   in 3d 15h",
		"codex        5h                   ███████▌··  75%   in 2h 54m",
		"             weekly               ███████▊··  78%   in 6d 9h",
		"             ↳ 1 free limit reset available",
		"opencode-go  5h                   ██████████ 100%   —",
		"             weekly               ████████▏·  81%   in 1d 0h",
		"             monthly              █████████▏  91%   in 24d 13h",
		"",
	}, "\n")

	if buf.String() != want {
		t.Fatalf("table mismatch:\ngot:\n%s\nwant:\n%s", buf.String(), want)
	}
}

func TestRenderTableVerboseGolden(t *testing.T) {
	now := fixedNow()
	agyOnly := []report.Report{sampleReports(now)[3]}
	var buf bytes.Buffer
	err := Render(&buf, agyOnly, Options{
		Mode:    ModeTable,
		Verbose: true,
		Now:     func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("Render error: %v", err)
	}

	want := strings.Join([]string{
		"TOOL         WINDOW               LEFT              RESETS",
		"agy          Gemini · 5h          ██████████ 100%   —",
		"             Gemini · weekly      ███▌······  35%   in 7h 19m",
		"             Claude/GPT · 5h      ██████████ 100%   —",
		"             Claude/GPT · weekly  ██████████ 100%   —",
		"",
	}, "\n")

	if buf.String() != want {
		t.Fatalf("verbose table mismatch:\ngot:\n%s\nwant:\n%s", buf.String(), want)
	}
}

func TestRenderTableVerboseOrdersKindsWithinGroup(t *testing.T) {
	now := fixedNow()
	// agy returns weekly before 5h; -v should order 5h, weekly, monthly within each group,
	// while preserving the provider's group order (Claude/GPT first, then Gemini).
	agyOutOfOrder := []report.Report{
		{
			Provider: "agy",
			Source:   report.SourceLive,
			Windows: []report.Window{
				report.NewWindow("Claude/GPT", report.KindMonthly, 10, nil, false),
				report.NewWindow("Claude/GPT", report.KindWeekly, 20, nil, false),
				report.NewWindow("Claude/GPT", report.Kind5h, 0, nil, false),
				report.NewWindow("Gemini", report.KindWeekly, 65, report.TimePtr(now.Add(7*time.Hour+19*time.Minute)), false),
				report.NewWindow("Gemini", report.Kind5h, 0, nil, false),
			},
		},
	}
	var buf bytes.Buffer
	if err := Render(&buf, agyOutOfOrder, Options{
		Mode:    ModeTable,
		Verbose: true,
		Now:     func() time.Time { return now },
	}); err != nil {
		t.Fatalf("Render error: %v", err)
	}

	want := strings.Join([]string{
		"TOOL         WINDOW                LEFT              RESETS",
		"agy          Claude/GPT · 5h       ██████████ 100%   —",
		"             Claude/GPT · weekly   ████████··  80%   —",
		"             Claude/GPT · monthly  █████████·  90%   —",
		"             Gemini · 5h           ██████████ 100%   —",
		"             Gemini · weekly       ███▌······  35%   in 7h 19m",
		"",
	}, "\n")

	if buf.String() != want {
		t.Fatalf("verbose kind order mismatch:\ngot:\n%s\nwant:\n%s", buf.String(), want)
	}
}

func TestRenderTableStaleAndError(t *testing.T) {
	now := fixedNow()
	reports := []report.Report{
		{
			Provider:  "claude",
			Error:     "not logged in — run 'claude'",
			Source:    report.SourceLive,
			FetchedAt: now,
		},
		{
			Provider:  "codex",
			Source:    report.SourceCache,
			Stale:     true,
			FetchedAt: now.Add(-14 * time.Minute),
			Windows: []report.Window{
				report.NewWindow("", report.Kind5h, 80, report.TimePtr(now.Add(45*time.Minute)), false),
			},
		},
	}

	var buf bytes.Buffer
	if err := Render(&buf, reports, Options{Mode: ModeTable, Now: func() time.Time { return now }}); err != nil {
		t.Fatalf("Render error: %v", err)
	}
	want := strings.Join([]string{
		"TOOL         WINDOW               LEFT              RESETS",
		"claude       not logged in — run 'claude'",
		"codex        5h                   ██········  20%   in 45m  (cached 14m ago)",
		"",
	}, "\n")
	if buf.String() != want {
		t.Fatalf("mismatch:\ngot:\n%s\nwant:\n%s", buf.String(), want)
	}
}

func TestRenderTableColors(t *testing.T) {
	now := fixedNow()
	reports := []report.Report{
		{
			Provider: "claude",
			Source:   report.SourceLive,
			Windows: []report.Window{
				report.NewWindow("", report.Kind5h, 75, nil, false),     // yellow (75% used)
				report.NewWindow("", report.KindWeekly, 90, nil, false), // red (90% used)
				report.NewWindow("", "extra", 50, nil, true),            // red (Limited)
			},
		},
	}
	var buf bytes.Buffer
	if err := Render(&buf, reports, Options{Mode: ModeTable, Color: true, Now: func() time.Time { return now }}); err != nil {
		t.Fatalf("Render error: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, ansiYellow+"██▌·······  25%"+ansiReset) {
		t.Errorf("expected yellow 25%% bar, got:\n%s", out)
	}
	if !strings.Contains(out, ansiRed+"█·········  10%"+ansiReset) {
		t.Errorf("expected red 10%% bar, got:\n%s", out)
	}
	if !strings.Contains(out, ansiRed+"█████·····  50%"+ansiReset) {
		t.Errorf("expected red limited bar, got:\n%s", out)
	}
}

func TestCollapseTieBreaks(t *testing.T) {
	now := fixedNow()
	t1 := now.Add(time.Hour)
	t2 := now.Add(2 * time.Hour)

	// 1. Tie on LeftPct: window with ResetsAt != nil wins, but no group tag since all equal.
	dws := collapseWindows([]report.Window{
		report.NewWindow("A", report.Kind5h, 0, nil, false),
		report.NewWindow("B", report.Kind5h, 0, &t1, false),
	})
	if len(dws) != 1 || dws[0].label != "5h" || dws[0].window.Group != "B" || dws[0].window.ResetsAt == nil {
		t.Fatalf("unexpected collapse result: %+v", dws)
	}

	// 2. Tie on LeftPct & ResetsAt != nil: first listed wins.
	dws = collapseWindows([]report.Window{
		report.NewWindow("First", report.KindWeekly, 50, &t1, false),
		report.NewWindow("Second", report.KindWeekly, 50, &t2, false),
	})
	if dws[0].window.Group != "First" || dws[0].label != "weekly" {
		t.Fatalf("expected First without tag, got %+v", dws[0])
	}

	// 3. Limited wins tie on LeftPct, and gets group tag because Limited differs.
	dws = collapseWindows([]report.Window{
		report.NewWindow("A", report.Kind5h, 100, &t1, false),
		report.NewWindow("B", report.Kind5h, 100, &t2, true),
	})
	if dws[0].window.Group != "B" || dws[0].label != "5h (B)" {
		t.Fatalf("expected B with tag, got %+v", dws[0])
	}
}

func TestRenderLineGolden(t *testing.T) {
	now := fixedNow()
	var buf bytes.Buffer
	if err := Render(&buf, sampleReports(now), Options{Mode: ModeLine, Now: func() time.Time { return now }}); err != nil {
		t.Fatalf("Render error: %v", err)
	}
	want := "agy 5h 100% wk 35%(G) │ claude 5h 97% wk 49% │ codex 5h 75% wk 78% │ go 5h 100% wk 81%\n"
	if buf.String() != want {
		t.Fatalf("line mismatch:\ngot:  %q\nwant: %q", buf.String(), want)
	}
}

func TestRenderLineEdgeCases(t *testing.T) {
	now := fixedNow()
	reports := []report.Report{
		{Provider: "agy", Error: "failed"},
		{
			Provider: "claude",
			Stale:    true,
			Windows: []report.Window{
				report.NewWindow("", report.Kind5h, 90, report.TimePtr(now.Add(42*time.Minute)), false), // 10% left -> shows countdown
				report.NewWindow("", report.KindWeekly, 51, nil, false),
			},
		},
		{
			Provider: "codex",
			Windows: []report.Window{
				report.NewWindow("", report.Kind5h, 100, report.TimePtr(now.Add(time.Hour)), true),
			},
		},
	}

	var plain bytes.Buffer
	if err := Render(&plain, reports, Options{Mode: ModeLine, Color: false, Now: func() time.Time { return now }}); err != nil {
		t.Fatalf("Render error: %v", err)
	}
	wantPlain := "agy err │ claude 5h ~10%(42m) wk ~49% │ codex 5h 0%!(1h) wk –\n"
	if plain.String() != wantPlain {
		t.Fatalf("plain line mismatch:\ngot:  %q\nwant: %q", plain.String(), wantPlain)
	}

	var colored bytes.Buffer
	if err := Render(&colored, reports, Options{Mode: ModeLine, Color: true, Now: func() time.Time { return now }}); err != nil {
		t.Fatalf("Render error: %v", err)
	}
	if !strings.Contains(colored.String(), ansiRed+"0%(1h)"+ansiReset) {
		t.Errorf("expected red 0%%(1h) in colored line, got %q", colored.String())
	}
	if strings.Contains(colored.String(), "0%!") {
		t.Errorf("did not expect ! suffix when color is enabled, got %q", colored.String())
	}

	// Combined group tag + low-quota reset countdown.
	combo := []report.Report{
		{
			Provider: "agy",
			Windows: []report.Window{
				report.NewWindow("Gemini", report.KindWeekly, 95, report.TimePtr(now.Add(2*time.Hour+15*time.Minute)), false),
				report.NewWindow("Claude/GPT", report.KindWeekly, 0, nil, false),
			},
		},
	}
	var comboBuf bytes.Buffer
	if err := Render(&comboBuf, combo, Options{Mode: ModeLine, Now: func() time.Time { return now }}); err != nil {
		t.Fatalf("Render error: %v", err)
	}
	wantCombo := "agy 5h – wk 5%(G,2h15m)\n"
	if comboBuf.String() != wantCombo {
		t.Fatalf("combo mismatch:\ngot:  %q\nwant: %q", comboBuf.String(), wantCombo)
	}
}

func TestRenderJSON(t *testing.T) {
	now := fixedNow()
	var buf bytes.Buffer
	if err := Render(&buf, sampleReports(now), Options{Mode: ModeJSON}); err != nil {
		t.Fatalf("Render error: %v", err)
	}
	var got []report.Report
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, buf.String())
	}
	if len(got) != 4 {
		t.Fatalf("expected 4 reports, got %d", len(got))
	}
	// Canonical order: agy, claude, codex, opencode-go.
	wantOrder := []string{"agy", "claude", "codex", "opencode-go"}
	for i, id := range wantOrder {
		if got[i].Provider != id {
			t.Errorf("got[%d].Provider = %q, want %q", i, got[i].Provider, id)
		}
	}
	// agy must be uncollapsed (4 windows).
	if len(got[0].Windows) != 4 {
		t.Errorf("expected uncollapsed 4 windows for agy, got %d", len(got[0].Windows))
	}

	// Empty slice marshals as [] not null.
	var empty bytes.Buffer
	if err := Render(&empty, nil, Options{Mode: ModeJSON}); err != nil {
		t.Fatalf("Render empty error: %v", err)
	}
	if strings.TrimSpace(empty.String()) != "[]" {
		t.Errorf("expected [], got %q", empty.String())
	}
}
