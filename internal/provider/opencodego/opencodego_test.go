package opencodego

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atakanttl/tokleft/internal/report"
)

func fixturePath(name string) string {
	return filepath.Join("..", "..", "..", "testdata", "opencode-go", name)
}

func installFakeOpenCode(t *testing.T, scriptBody string) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "opencode")
	content := "#!/bin/sh\n" + scriptBody + "\n"
	if err := os.WriteFile(bin, []byte(content), 0o755); err != nil {
		t.Fatalf("write fake opencode: %v", err)
	}
	t.Setenv("PATH", dir)
}

func TestDetect(t *testing.T) {
	p := New()
	if p.ID() != "opencode-go" {
		t.Fatalf("ID() = %q, want %q", p.ID(), "opencode-go")
	}

	t.Setenv("OPENCODE_API_KEY", "")
	t.Setenv("PATH", t.TempDir())
	if p.Detect() {
		t.Fatal("Detect() = true when neither OPENCODE_API_KEY nor opencode is present")
	}

	t.Setenv("OPENCODE_API_KEY", "test-key")
	if !p.Detect() {
		t.Fatal("Detect() = false when OPENCODE_API_KEY is set")
	}

	t.Setenv("OPENCODE_API_KEY", "")
	installFakeOpenCode(t, "exit 0")
	if !p.Detect() {
		t.Fatal("Detect() = false when opencode is on PATH")
	}
}

func TestFetchHappyPathWithAPIKey(t *testing.T) {
	body, err := os.ReadFile(fixturePath("usage_ok.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	var gotAuth, gotUA, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotUA = r.Header.Get("User-Agent")
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	t.Setenv("OPENCODE_API_KEY", "test-api-key")
	t.Setenv("TOKLEFT_OPENCODE_URL", srv.URL)

	var debugCalls int
	origHook := report.DebugHook
	report.DebugHook = func(provider, label string, raw []byte) {
		debugCalls++
		if provider != "opencode-go" || label != "usage" {
			t.Errorf("unexpected debug call: (%q, %q)", provider, label)
		}
	}
	t.Cleanup(func() { report.DebugHook = origHook })

	rep, err := New().Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	if debugCalls != 1 {
		t.Fatalf("debugCalls = %d, want 1", debugCalls)
	}
	if gotPath != "/v1/usage" {
		t.Fatalf("request path = %q, want /v1/usage", gotPath)
	}
	if gotAuth != "Bearer test-api-key" {
		t.Fatalf("Authorization = %q, want Bearer test-api-key", gotAuth)
	}
	if !strings.HasPrefix(gotUA, "tokleft/") {
		t.Fatalf("User-Agent = %q, want tokleft/<version>", gotUA)
	}

	if len(rep.Windows) != 3 {
		t.Fatalf("len(Windows) = %d, want 3", len(rep.Windows))
	}

	// rolling with percent == 0 -> ResetsAt must be nil
	if rep.Windows[0].Kind != report.Kind5h || rep.Windows[0].LeftPct != 100 || rep.Windows[0].ResetsAt != nil {
		t.Fatalf("rolling window = %+v, want Kind5h LeftPct=100 ResetsAt=nil", rep.Windows[0])
	}
	if rep.Windows[1].Kind != report.KindWeekly || rep.Windows[1].UsedPct != 19 || rep.Windows[1].LeftPct != 81 || rep.Windows[1].ResetsAt == nil {
		t.Fatalf("weekly window = %+v, unexpected", rep.Windows[1])
	}
	if rep.Windows[2].Kind != report.KindMonthly || rep.Windows[2].UsedPct != 9 || rep.Windows[2].LeftPct != 91 || rep.Windows[2].ResetsAt == nil {
		t.Fatalf("monthly window = %+v, unexpected", rep.Windows[2])
	}
}

func TestFetchTokenFromAuthExport(t *testing.T) {
	body, err := os.ReadFile(fixturePath("usage_ok.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	futureMs := time.Now().Add(time.Hour).UnixMilli()
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	t.Setenv("OPENCODE_API_KEY", "")
	t.Setenv("TOKLEFT_OPENCODE_URL", srv.URL)

	authJSON := fmt.Sprintf(`[
		{"integrationID": "other", "active": true, "value": {"access": "wrong"}},
		{"integrationID": "opencode", "active": false, "value": {"access": "inactive"}},
		{"integrationID": "opencode", "active": true, "value": {"access": "oauth-tok", "expires": %d}}
	]`, futureMs)
	installFakeOpenCode(t, fmt.Sprintf("/bin/cat <<'EOF'\n%s\nEOF", authJSON))

	// Ensure DebugHook is NOT called with auth export output
	var debugLabels []string
	origHook := report.DebugHook
	report.DebugHook = func(provider, label string, raw []byte) {
		debugLabels = append(debugLabels, label)
	}
	t.Cleanup(func() { report.DebugHook = origHook })

	if _, err := New().Fetch(context.Background()); err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	if gotAuth != "Bearer oauth-tok" {
		t.Fatalf("Authorization = %q, want Bearer oauth-tok", gotAuth)
	}
	if len(debugLabels) != 1 || debugLabels[0] != "usage" {
		t.Fatalf("debugLabels = %v, want [usage]", debugLabels)
	}
}

func TestFetchExpiredToken(t *testing.T) {
	pastMs := time.Now().Add(-time.Hour).UnixMilli()
	t.Setenv("OPENCODE_API_KEY", "")
	authJSON := fmt.Sprintf(`[{"integrationID": "opencode", "active": true, "value": {"access": "old", "expires": %d}}]`, pastMs)
	installFakeOpenCode(t, fmt.Sprintf("/bin/cat <<'EOF'\n%s\nEOF", authJSON))

	_, err := New().Fetch(context.Background())
	if err == nil || !strings.Contains(err.Error(), "token expired") {
		t.Fatalf("err = %v, want 'token expired'", err)
	}
}

func TestFetchRateLimitedAndPartial(t *testing.T) {
	t.Setenv("OPENCODE_API_KEY", "k")

	t.Run("rate-limited", func(t *testing.T) {
		body, _ := os.ReadFile(fixturePath("usage_limited.json"))
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(body)
		}))
		defer srv.Close()
		t.Setenv("TOKLEFT_OPENCODE_URL", srv.URL)

		rep, err := New().Fetch(context.Background())
		if err != nil {
			t.Fatalf("Fetch() error = %v", err)
		}
		if len(rep.Windows) != 2 || !rep.Windows[0].Limited || rep.Windows[0].LeftPct != 0 {
			t.Fatalf("windows = %+v, want rolling limited", rep.Windows)
		}
	})

	t.Run("partial/null fields", func(t *testing.T) {
		body, _ := os.ReadFile(fixturePath("usage_partial.json"))
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(body)
		}))
		defer srv.Close()
		t.Setenv("TOKLEFT_OPENCODE_URL", srv.URL)

		rep, err := New().Fetch(context.Background())
		if err != nil {
			t.Fatalf("Fetch() error = %v", err)
		}
		if len(rep.Windows) != 1 || rep.Windows[0].Kind != report.KindMonthly || rep.Windows[0].ResetsAt != nil {
			t.Fatalf("windows = %+v, want 1 monthly window with nil ResetsAt", rep.Windows)
		}
	})
}

func TestFetchAuthFailures(t *testing.T) {
	t.Setenv("OPENCODE_API_KEY", "k")

	t.Run("401", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		}))
		defer srv.Close()
		t.Setenv("TOKLEFT_OPENCODE_URL", srv.URL)

		_, err := New().Fetch(context.Background())
		if err == nil || !strings.Contains(err.Error(), "not signed in") {
			t.Fatalf("err = %v, want 'not signed in'", err)
		}
	})

	t.Run("403 EntitlementError", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"type":"EntitlementError","message":"OpenCode Go subscription required."}}`))
		}))
		defer srv.Close()
		t.Setenv("TOKLEFT_OPENCODE_URL", srv.URL)

		_, err := New().Fetch(context.Background())
		if err == nil || err.Error() != "OpenCode Go subscription required." {
			t.Fatalf("err = %v, want verbatim EntitlementError message", err)
		}
	})

	t.Run("no opencode auth entry", func(t *testing.T) {
		t.Setenv("OPENCODE_API_KEY", "")
		installFakeOpenCode(t, `echo '[]'`)
		_, err := New().Fetch(context.Background())
		if err == nil || !strings.Contains(err.Error(), "not signed in") {
			t.Fatalf("err = %v, want 'not signed in'", err)
		}
	})
}

func TestFetchNetworkAndContextErrors(t *testing.T) {
	t.Setenv("OPENCODE_API_KEY", "k")

	t.Run("network error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		url := srv.URL
		srv.Close()
		t.Setenv("TOKLEFT_OPENCODE_URL", url)

		_, err := New().Fetch(context.Background())
		if err == nil || err.Error() != "network error — could not reach opencode.ai" {
			t.Fatalf("err = %v, want 'network error — could not reach opencode.ai'", err)
		}
	})

	t.Run("context canceled", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}))
		defer srv.Close()
		t.Setenv("TOKLEFT_OPENCODE_URL", srv.URL)

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := New().Fetch(ctx)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	})
}
