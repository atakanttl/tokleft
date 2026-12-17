package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/atakanttl/tokleft/internal/report"
)

type fakeProvider struct {
	id       string
	detected bool
	fetchFn  func(ctx context.Context) (report.Report, error)
}

func (f fakeProvider) ID() string   { return f.id }
func (f fakeProvider) Detect() bool { return f.detected }
func (f fakeProvider) Fetch(ctx context.Context) (report.Report, error) {
	return f.fetchFn(ctx)
}

func fixedNow() time.Time {
	return time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
}

func TestMainFlagsAndExitCodes(t *testing.T) {
	now := fixedNow()
	providers := []report.Provider{
		fakeProvider{
			id:       "agy",
			detected: true,
			fetchFn: func(ctx context.Context) (report.Report, error) {
				report.Debug("agy", "stdout", []byte(`{"token":"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjMifQ.sig"}`))
				return report.Report{
					Provider: "agy",
					Source:   report.SourceLive,
					Windows:  []report.Window{report.NewWindow("Gemini", report.Kind5h, 10, nil, false)},
				}, nil
			},
		},
		fakeProvider{
			id:       "claude",
			detected: false, // not detected
			fetchFn: func(ctx context.Context) (report.Report, error) {
				return report.Report{}, errors.New("not logged in — run 'claude'")
			},
		},
		fakeProvider{
			id:       "opencode-go",
			detected: true,
			fetchFn: func(ctx context.Context) (report.Report, error) {
				return report.Report{
					Provider: "opencode-go",
					Source:   report.SourceLive,
					Windows:  []report.Window{report.NewWindow("", report.Kind5h, 20, nil, false)},
				}, nil
			},
		},
	}

	t.Run("unknown flag exits 2", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run([]string{"--bogus"}, &out, &errBuf, providers, false, func() time.Time { return now }, t.TempDir())
		if code != 2 {
			t.Fatalf("got exit %d, want 2", code)
		}
		if !strings.Contains(errBuf.String(), "unknown flag") {
			t.Errorf("expected unknown flag error, got %q", errBuf.String())
		}
	})

	t.Run("unknown provider exits 2", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run([]string{"cursor"}, &out, &errBuf, providers, false, func() time.Time { return now }, t.TempDir())
		if code != 2 {
			t.Fatalf("got exit %d, want 2", code)
		}
		if !strings.Contains(errBuf.String(), "unknown provider") {
			t.Errorf("expected unknown provider error, got %q", errBuf.String())
		}
	})

	t.Run("defaults to line output and skips undetected when none named", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run(nil, &out, &errBuf, providers, false, func() time.Time { return now }, t.TempDir())
		if code != 0 {
			t.Fatalf("got exit %d, want 0 (stderr: %s)", code, errBuf.String())
		}
		want := "agy 5h 90% wk – │ go 5h 80% wk –\n"
		if out.String() != want {
			t.Fatalf("got %q, want %q", out.String(), want)
		}

		// Explicit --line produces the same output.
		out.Reset()
		code = run([]string{"--line"}, &out, &errBuf, providers, false, func() time.Time { return now }, t.TempDir())
		if code != 0 {
			t.Fatalf("got exit %d, want 0", code)
		}
		if out.String() != want {
			t.Fatalf("--line got %q, want %q", out.String(), want)
		}
	})

	t.Run("table and verbose flags", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run([]string{"--table", "agy"}, &out, &errBuf, providers, false, func() time.Time { return now }, t.TempDir())
		if code != 0 {
			t.Fatalf("got exit %d, want 0", code)
		}
		if !strings.Contains(out.String(), "TOOL") || !strings.Contains(out.String(), "agy") {
			t.Errorf("expected table output for --table, got:\n%s", out.String())
		}

		// -v implies verbose table mode.
		out.Reset()
		code = run([]string{"-v", "agy"}, &out, &errBuf, providers, false, func() time.Time { return now }, t.TempDir())
		if code != 0 {
			t.Fatalf("got exit %d, want 0", code)
		}
		if !strings.Contains(out.String(), "Gemini · 5h") {
			t.Errorf("expected verbose table output for -v, got:\n%s", out.String())
		}

		// --line -v stays in line mode.
		out.Reset()
		code = run([]string{"--line", "-v", "agy"}, &out, &errBuf, providers, false, func() time.Time { return now }, t.TempDir())
		if code != 0 {
			t.Fatalf("got exit %d, want 0", code)
		}
		if out.String() != "agy 5h 90% wk –\n" {
			t.Errorf("expected line output for --line -v, got %q", out.String())
		}
	})

	t.Run("named undetected provider renders error row and exits 1", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run([]string{"--table", "claude", "go"}, &out, &errBuf, providers, false, func() time.Time { return now }, t.TempDir())
		if code != 1 {
			t.Fatalf("got exit %d, want 1", code)
		}
		if !strings.Contains(out.String(), "claude       not logged in — run 'claude'") {
			t.Errorf("expected claude error row in:\n%s", out.String())
		}
		if !strings.Contains(out.String(), "opencode-go") {
			t.Errorf("expected opencode-go row in:\n%s", out.String())
		}
	})

	t.Run("debug redacts secrets to stderr", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run([]string{"--debug", "--json", "agy"}, &out, &errBuf, providers, false, func() time.Time { return now }, t.TempDir())
		if code != 0 {
			t.Fatalf("got exit %d, want 0", code)
		}
		if strings.Contains(errBuf.String(), "eyJhbGci") {
			t.Errorf("debug leaked JWT: %s", errBuf.String())
		}
		if !strings.Contains(errBuf.String(), "[REDACTED]") {
			t.Errorf("expected [REDACTED] in debug output: %s", errBuf.String())
		}
		var reps []report.Report
		if err := json.Unmarshal(out.Bytes(), &reps); err != nil {
			t.Fatalf("invalid json: %v", err)
		}
		if len(reps) != 1 || reps[0].Provider != "agy" {
			t.Errorf("unexpected json reports: %+v", reps)
		}
	})

	t.Run("timeout cancels slow provider", func(t *testing.T) {
		slow := []report.Provider{
			fakeProvider{
				id:       "codex",
				detected: true,
				fetchFn: func(ctx context.Context) (report.Report, error) {
					<-ctx.Done()
					return report.Report{}, ctx.Err()
				},
			},
		}
		var out, errBuf bytes.Buffer
		cacheDir := t.TempDir()
		code := run([]string{"--timeout", "20ms"}, &out, &errBuf, slow, false, func() time.Time { return now }, cacheDir)
		if code != 1 {
			t.Fatalf("got exit %d, want 1", code)
		}
		if out.String() != "codex err\n" {
			t.Errorf("got %q, want %q", out.String(), "codex err\n")
		}

		// Table mode should show friendly timeout message.
		out.Reset()
		errBuf.Reset()
		code = run([]string{"--timeout", "20ms", "--table"}, &out, &errBuf, slow, false, func() time.Time { return now }, cacheDir)
		if code != 1 {
			t.Fatalf("got exit %d, want 1", code)
		}
		if !strings.Contains(out.String(), "codex        timed out after 20ms") {
			t.Errorf("expected friendly timeout message, got:\n%s", out.String())
		}
	})

	t.Run("strips redundant provider prefix from error", func(t *testing.T) {
		prefixed := []report.Provider{
			fakeProvider{
				id:       "opencode-go",
				detected: true,
				fetchFn: func(ctx context.Context) (report.Report, error) {
					return report.Report{}, errors.New("opencode-go: request failed: connection refused")
				},
			},
		}
		var out, errBuf bytes.Buffer
		code := run([]string{"--table"}, &out, &errBuf, prefixed, false, func() time.Time { return now }, t.TempDir())
		if code != 1 {
			t.Fatalf("got exit %d, want 1", code)
		}
		if !strings.Contains(out.String(), "opencode-go  request failed: connection refused") {
			t.Errorf("expected stripped prefix, got:\n%s", out.String())
		}
		if strings.Contains(out.String(), "opencode-go: request failed") {
			t.Errorf("redundant prefix still present in:\n%s", out.String())
		}
	})

	t.Run("color disabled by NO_COLOR and --no-color", func(t *testing.T) {
		redProv := []report.Provider{
			fakeProvider{
				id:       "agy",
				detected: true,
				fetchFn: func(ctx context.Context) (report.Report, error) {
					return report.Report{
						Provider: "agy",
						Source:   report.SourceLive,
						Windows:  []report.Window{report.NewWindow("", report.Kind5h, 95, nil, true)},
					}, nil
				},
			},
		}

		// TTY with color enabled
		var out1, err1 bytes.Buffer
		run([]string{"--line"}, &out1, &err1, redProv, true, func() time.Time { return now }, t.TempDir())
		if !strings.Contains(out1.String(), "\033[31m") {
			t.Errorf("expected ANSI red on TTY, got %q", out1.String())
		}

		// --no-color disables color even on TTY
		var out2, err2 bytes.Buffer
		run([]string{"--line", "--no-color"}, &out2, &err2, redProv, true, func() time.Time { return now }, t.TempDir())
		if strings.Contains(out2.String(), "\033[") {
			t.Errorf("did not expect ANSI with --no-color, got %q", out2.String())
		}

		// NO_COLOR disables color even on TTY
		t.Setenv("NO_COLOR", "1")
		var out3, err3 bytes.Buffer
		run([]string{"--line"}, &out3, &err3, redProv, true, func() time.Time { return now }, t.TempDir())
		if strings.Contains(out3.String(), "\033[") {
			t.Errorf("did not expect ANSI with NO_COLOR, got %q", out3.String())
		}
	})

	t.Run("help and version", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		cacheDir := t.TempDir()
		if code := run([]string{"--version"}, &out, &errBuf, providers, false, func() time.Time { return now }, cacheDir); code != 0 || !strings.Contains(out.String(), "tokleft ") {
			t.Errorf("unexpected --version result: code=%d out=%q", code, out.String())
		}
		out.Reset()
		if code := run([]string{"--help"}, &out, &errBuf, providers, false, func() time.Time { return now }, cacheDir); code != 0 || !strings.Contains(out.String(), "Usage:") {
			t.Errorf("unexpected --help result: code=%d out=%q", code, out.String())
		}
	})
}

func TestCachingAndMaxAge(t *testing.T) {
	now := fixedNow()
	nowFn := func() time.Time { return now }
	cacheDir := t.TempDir()

	calls := 0
	shouldFail := false
	resetAt := now.Add(10 * time.Minute)

	providers := []report.Provider{
		fakeProvider{
			id:       "claude",
			detected: true,
			fetchFn: func(ctx context.Context) (report.Report, error) {
				calls++
				if shouldFail {
					return report.Report{}, errors.New("network down")
				}
				return report.Report{
					Provider:  "claude",
					Source:    report.SourceLive,
					FetchedAt: now,
					Windows:   []report.Window{report.NewWindow("", report.Kind5h, 40, &resetAt, false)},
				}, nil
			},
		},
	}

	// 1. Default (--max-age 0) does live fetch and writes cache.
	var out, errBuf bytes.Buffer
	if code := run([]string{"--json"}, &out, &errBuf, providers, false, nowFn, cacheDir); code != 0 {
		t.Fatalf("run 1 exit %d", code)
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}

	// 2. Within --max-age 60s -> cache hit, Fetch not called.
	now = now.Add(30 * time.Second)
	out.Reset()
	if code := run([]string{"--max-age", "60s", "--json"}, &out, &errBuf, providers, false, nowFn, cacheDir); code != 0 {
		t.Fatalf("run 2 exit %d", code)
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1 (should have hit cache)", calls)
	}
	var reps []report.Report
	if err := json.Unmarshal(out.Bytes(), &reps); err != nil {
		t.Fatal(err)
	}
	if reps[0].Source != report.SourceCache || reps[0].Stale {
		t.Errorf("unexpected report on max-age hit: %+v", reps[0])
	}

	// 3. Past --max-age 60s and live fetch fails -> stale fallback (<24h), exits 0.
	now = now.Add(15 * time.Minute) // past resetAt too!
	shouldFail = true
	out.Reset()
	if code := run([]string{"--max-age=60s", "--json"}, &out, &errBuf, providers, false, nowFn, cacheDir); code != 0 {
		t.Fatalf("run 3 (stale fallback) exit %d, want 0", code)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
	reps = nil
	if err := json.Unmarshal(out.Bytes(), &reps); err != nil {
		t.Fatal(err)
	}
	if !reps[0].Stale || reps[0].Source != report.SourceCache || reps[0].Error != "" {
		t.Errorf("expected stale cache fallback, got: %+v", reps[0])
	}
	if !reps[0].FetchedAt.Equal(fixedNow()) {
		t.Errorf("FetchedAt = %v, want %v", reps[0].FetchedAt, fixedNow())
	}
	// Past-reset window should be normalized to 100% left.
	if reps[0].Windows[0].LeftPct != 100 || reps[0].Windows[0].ResetsAt != nil {
		t.Errorf("expected normalized window, got: %+v", reps[0].Windows[0])
	}

	// 4. Past 24h and live fetch fails -> error, exits 1.
	now = fixedNow().Add(25 * time.Hour)
	out.Reset()
	if code := run([]string{"--json"}, &out, &errBuf, providers, false, nowFn, cacheDir); code != 1 {
		t.Fatalf("run 4 (expired stale) exit %d, want 1", code)
	}

	// 5. Invalid --max-age exits 2.
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"--max-age", "-5s"}, &out, &errBuf, providers, false, nowFn, cacheDir); code != 2 {
		t.Fatalf("invalid --max-age exit %d, want 2", code)
	}
}

func TestStaleProviderFallbackNotCachedAsFresh(t *testing.T) {
	now := fixedNow()
	nowFn := func() time.Time { return now }
	cacheDir := t.TempDir()

	calls := 0
	providers := []report.Provider{
		fakeProvider{
			id:       "claude",
			detected: true,
			fetchFn: func(ctx context.Context) (report.Report, error) {
				calls++
				return report.Report{
					Provider:  "claude",
					Source:    report.SourceCache,
					Stale:     true,
					FetchedAt: now.Add(-10 * time.Minute),
					Windows:   []report.Window{report.NewWindow("", report.Kind5h, 30, nil, false)},
				}, nil
			},
		},
	}

	var out, errBuf bytes.Buffer
	if code := run([]string{"--max-age", "60s"}, &out, &errBuf, providers, false, nowFn, cacheDir); code != 0 {
		t.Fatalf("run 1 exit %d", code)
	}
	// Second run within 60s must still call Fetch because the first result was a stale fallback.
	now = now.Add(10 * time.Second)
	out.Reset()
	if code := run([]string{"--max-age", "60s"}, &out, &errBuf, providers, false, nowFn, cacheDir); code != 0 {
		t.Fatalf("run 2 exit %d", code)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2 (stale fallback must not be cached as fresh)", calls)
	}
}

func TestSWRAndBackgroundRefresh(t *testing.T) {
	now := fixedNow()
	nowFn := func() time.Time { return now }
	cacheDir := t.TempDir()

	calls := 0
	usedPct := 20.0
	providers := []report.Provider{
		fakeProvider{
			id:       "agy",
			detected: true,
			fetchFn: func(ctx context.Context) (report.Report, error) {
				calls++
				return report.Report{
					Provider:  "agy",
					Source:    report.SourceLive,
					FetchedAt: now,
					Windows:   []report.Window{report.NewWindow("", report.Kind5h, usedPct, nil, false)},
				}, nil
			},
		},
	}

	var refreshed []string
	bgHook := func(_ time.Duration, ids []string) {
		refreshed = append(refreshed, ids...)
	}

	// 1. Cold cache with --swr -> fetches live synchronously, no bg refresh.
	var out, errBuf bytes.Buffer
	code := runWithEnv(context.Background(), runEnv{
		args:      []string{"--swr", "--max-age", "60s"},
		stdout:    &out,
		stderr:    &errBuf,
		providers: providers,
		now:       nowFn,
		cacheDir:  cacheDir,
		bgRefresh: bgHook,
	})
	if code != 0 || calls != 1 || len(refreshed) != 0 {
		t.Fatalf("cold swr: code=%d calls=%d refreshed=%v", code, calls, refreshed)
	}

	// 2. Expired cache with --swr -> returns stale immediately without calling Fetch, triggers bg refresh.
	now = now.Add(2 * time.Minute)
	out.Reset()
	code = runWithEnv(context.Background(), runEnv{
		args:      []string{"--swr", "--max-age", "60s"},
		stdout:    &out,
		stderr:    &errBuf,
		providers: providers,
		now:       nowFn,
		cacheDir:  cacheDir,
		bgRefresh: bgHook,
	})
	if code != 0 {
		t.Fatalf("expired swr exit %d", code)
	}
	if calls != 1 {
		t.Fatalf("expired swr should not call Fetch synchronously, calls=%d", calls)
	}
	if !reflect.DeepEqual(refreshed, []string{"agy"}) {
		t.Fatalf("refreshed = %v, want [agy]", refreshed)
	}
	if !strings.Contains(out.String(), "~80%") {
		t.Errorf("expected stale ~80%% output, got %q", out.String())
	}

	// 3. --bg-refresh updates cache silently without printing anything.
	usedPct = 50.0
	out.Reset()
	code = runWithEnv(context.Background(), runEnv{
		args:      []string{"--bg-refresh", "agy"},
		stdout:    &out,
		stderr:    &errBuf,
		providers: providers,
		now:       nowFn,
		cacheDir:  cacheDir,
	})
	if code != 0 || calls != 2 || out.Len() != 0 {
		t.Fatalf("bg-refresh: code=%d calls=%d out=%q", code, calls, out.String())
	}

	// 4. Next --max-age 60s call sees the refreshed 50% value from cache.
	out.Reset()
	code = run([]string{"--max-age", "60s"}, &out, &errBuf, providers, false, nowFn, cacheDir)
	if code != 0 || calls != 2 || !strings.Contains(out.String(), "50%") {
		t.Fatalf("post-refresh: code=%d calls=%d out=%q", code, calls, out.String())
	}
}

func TestBelowFilter(t *testing.T) {
	now := fixedNow()
	providers := []report.Provider{
		fakeProvider{
			id:       "agy",
			detected: true,
			fetchFn: func(ctx context.Context) (report.Report, error) {
				return report.Report{
					Provider: "agy",
					Windows:  []report.Window{report.NewWindow("", report.Kind5h, 10, nil, false)}, // 90% left
				}, nil
			},
		},
		fakeProvider{
			id:       "claude",
			detected: true,
			fetchFn: func(ctx context.Context) (report.Report, error) {
				return report.Report{
					Provider: "claude",
					Windows:  []report.Window{report.NewWindow("", report.Kind5h, 85, nil, false)}, // 15% left
				}, nil
			},
		},
	}

	var out, errBuf bytes.Buffer
	code := run([]string{"--below", "25"}, &out, &errBuf, providers, false, func() time.Time { return now }, t.TempDir())
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if out.String() != "claude 5h 15% wk –\n" {
		t.Fatalf("got %q, want only claude", out.String())
	}

	// When all providers are above threshold, output is empty and exit is 0.
	out.Reset()
	code = run([]string{"--below", "10"}, &out, &errBuf, providers, false, func() time.Time { return now }, t.TempDir())
	if code != 0 || out.Len() != 0 {
		t.Fatalf("expected empty output and exit 0, got code=%d out=%q", code, out.String())
	}
}

func TestWatchAndDebugTiming(t *testing.T) {
	now := fixedNow()
	calls := 0
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	providers := []report.Provider{
		fakeProvider{
			id:       "agy",
			detected: true,
			fetchFn: func(ctx context.Context) (report.Report, error) {
				calls++
				if calls >= 2 {
					cancel()
				}
				return report.Report{
					Provider: "agy",
					Windows:  []report.Window{report.NewWindow("", report.Kind5h, 10, nil, false)},
				}, nil
			},
		},
	}

	var out, errBuf bytes.Buffer
	code := runWithEnv(ctx, runEnv{
		args:      []string{"--watch", "10ms", "--debug"},
		stdout:    &out,
		stderr:    &errBuf,
		providers: providers,
		now:       func() time.Time { return now },
		cacheDir:  t.TempDir(),
	})
	if code != 0 {
		t.Fatalf("watch exit %d", code)
	}
	if calls < 2 {
		t.Fatalf("expected at least 2 watch ticks, got %d", calls)
	}
	if !strings.Contains(errBuf.String(), "[debug] agy (timing):") {
		t.Errorf("expected timing debug output, got %q", errBuf.String())
	}
}

func TestConfigDefaultsAndCLIOverride(t *testing.T) {
	now := fixedNow()
	cfgPath := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(cfgPath, []byte("format = table\nproviders = agy\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	providers := []report.Provider{
		fakeProvider{
			id:       "agy",
			detected: true,
			fetchFn: func(ctx context.Context) (report.Report, error) {
				return report.Report{
					Provider: "agy",
					Windows:  []report.Window{report.NewWindow("", report.Kind5h, 10, nil, false)},
				}, nil
			},
		},
		fakeProvider{
			id:       "claude",
			detected: true,
			fetchFn: func(ctx context.Context) (report.Report, error) {
				return report.Report{
					Provider: "claude",
					Windows:  []report.Window{report.NewWindow("", report.Kind5h, 20, nil, false)},
				}, nil
			},
		},
	}

	// Config selects table format and only agy.
	var out, errBuf bytes.Buffer
	code := runWithEnv(context.Background(), runEnv{
		stdout:     &out,
		stderr:     &errBuf,
		providers:  providers,
		now:        func() time.Time { return now },
		cacheDir:   t.TempDir(),
		configPath: cfgPath,
	})
	if code != 0 {
		t.Fatalf("exit %d (stderr: %s)", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "TOOL") || !strings.Contains(out.String(), "agy") || strings.Contains(out.String(), "claude") {
		t.Errorf("unexpected config-driven output:\n%s", out.String())
	}

	// CLI flags override config format and providers.
	out.Reset()
	code = runWithEnv(context.Background(), runEnv{
		args:       []string{"--line", "claude"},
		stdout:     &out,
		stderr:     &errBuf,
		providers:  providers,
		now:        func() time.Time { return now },
		cacheDir:   t.TempDir(),
		configPath: cfgPath,
	})
	if code != 0 || out.String() != "claude 5h 80% wk –\n" {
		t.Fatalf("CLI override failed: code=%d out=%q", code, out.String())
	}
}
