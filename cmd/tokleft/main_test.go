package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
		code := run([]string{"--bogus"}, &out, &errBuf, providers, false, func() time.Time { return now })
		if code != 2 {
			t.Fatalf("got exit %d, want 2", code)
		}
		if !strings.Contains(errBuf.String(), "unknown flag") {
			t.Errorf("expected unknown flag error, got %q", errBuf.String())
		}
	})

	t.Run("unknown provider exits 2", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run([]string{"cursor"}, &out, &errBuf, providers, false, func() time.Time { return now })
		if code != 2 {
			t.Fatalf("got exit %d, want 2", code)
		}
		if !strings.Contains(errBuf.String(), "unknown provider") {
			t.Errorf("expected unknown provider error, got %q", errBuf.String())
		}
	})

	t.Run("skips undetected when none named", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run([]string{"--line"}, &out, &errBuf, providers, false, func() time.Time { return now })
		if code != 0 {
			t.Fatalf("got exit %d, want 0 (stderr: %s)", code, errBuf.String())
		}
		want := "agy 5h 90% wk – │ go 5h 80% wk –\n"
		if out.String() != want {
			t.Fatalf("got %q, want %q", out.String(), want)
		}
	})

	t.Run("named undetected provider renders error row and exits 1", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run([]string{"claude", "go"}, &out, &errBuf, providers, false, func() time.Time { return now })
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
		code := run([]string{"--debug", "--json", "agy"}, &out, &errBuf, providers, false, func() time.Time { return now })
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
		code := run([]string{"--timeout", "20ms", "--line"}, &out, &errBuf, slow, false, func() time.Time { return now })
		if code != 1 {
			t.Fatalf("got exit %d, want 1", code)
		}
		if out.String() != "codex err\n" {
			t.Errorf("got %q, want %q", out.String(), "codex err\n")
		}

		// Table mode should show friendly timeout message.
		out.Reset()
		errBuf.Reset()
		code = run([]string{"--timeout", "20ms"}, &out, &errBuf, slow, false, func() time.Time { return now })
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
		code := run(nil, &out, &errBuf, prefixed, false, func() time.Time { return now })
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
		run([]string{"--line"}, &out1, &err1, redProv, true, func() time.Time { return now })
		if !strings.Contains(out1.String(), "\033[31m") {
			t.Errorf("expected ANSI red on TTY, got %q", out1.String())
		}

		// --no-color disables color even on TTY
		var out2, err2 bytes.Buffer
		run([]string{"--line", "--no-color"}, &out2, &err2, redProv, true, func() time.Time { return now })
		if strings.Contains(out2.String(), "\033[") {
			t.Errorf("did not expect ANSI with --no-color, got %q", out2.String())
		}

		// NO_COLOR disables color even on TTY
		t.Setenv("NO_COLOR", "1")
		var out3, err3 bytes.Buffer
		run([]string{"--line"}, &out3, &err3, redProv, true, func() time.Time { return now })
		if strings.Contains(out3.String(), "\033[") {
			t.Errorf("did not expect ANSI with NO_COLOR, got %q", out3.String())
		}
	})

	t.Run("help and version", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		if code := run([]string{"--version"}, &out, &errBuf, providers, false, func() time.Time { return now }); code != 0 || !strings.Contains(out.String(), "tokleft ") {
			t.Errorf("unexpected --version result: code=%d out=%q", code, out.String())
		}
		out.Reset()
		if code := run([]string{"--help"}, &out, &errBuf, providers, false, func() time.Time { return now }); code != 0 || !strings.Contains(out.String(), "Usage:") {
			t.Errorf("unexpected --help result: code=%d out=%q", code, out.String())
		}
	})
}
