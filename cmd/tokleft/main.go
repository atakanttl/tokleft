// Command tokleft shows remaining plan quota across agy, Claude Code, Codex, and OpenCode Go.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/atakanttl/tokleft/internal/cache"
	"github.com/atakanttl/tokleft/internal/config"
	"github.com/atakanttl/tokleft/internal/provider/agy"
	"github.com/atakanttl/tokleft/internal/provider/claude"
	"github.com/atakanttl/tokleft/internal/provider/codex"
	"github.com/atakanttl/tokleft/internal/provider/opencodego"
	"github.com/atakanttl/tokleft/internal/redact"
	"github.com/atakanttl/tokleft/internal/render"
	"github.com/atakanttl/tokleft/internal/report"
)

var version = "dev"

func resolvedVersion() string {
	if version != "" && version != "dev" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		if info.Main.Version != "" && info.Main.Version != "(devel)" {
			return info.Main.Version
		}
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" && len(s.Value) >= 7 {
				return "dev-" + s.Value[:7]
			}
		}
	}
	return "dev"
}

const usageText = `tokleft — show remaining plan quota across coding agents

Usage:
  tokleft [flags] [PROVIDER...]

Providers:
  agy, claude, codex, opencode-go (alias: go)

Flags:
  --table                    Output full table with progress bars and reset times
  --line                     Output one-line summary (default)
  --json                     Output normalized JSON
  -v, --verbose              Show full table with every window uncollapsed
  --timeout DURATION         Per-provider timeout (default 8s)
  --max-age DURATION         Use cached result if written within DURATION (default 0)
  --swr, --stale-while-revalidate
                             Return cached result immediately and refresh in background
  --below PCT                Only show providers with a window below PCT% left (or limited)
  --watch DURATION           Re-run every DURATION until interrupted
  --no-color                 Disable ANSI colors (also honors NO_COLOR)
  --debug                    Print redacted raw responses and timings to stderr
  --version                  Print version and exit
  -h, --help                 Show this help and exit
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	code := runWithEnv(ctx, runEnv{
		args:       os.Args[1:],
		stdout:     os.Stdout,
		stderr:     os.Stderr,
		providers:  defaultProviders(),
		isTTY:      isCharDevice(os.Stdout),
		now:        time.Now,
		cacheDir:   cache.DefaultDir(),
		configPath: config.DefaultPath(),
		bgRefresh:  spawnBackgroundRefresh,
	})
	os.Exit(code)
}

type runEnv struct {
	args       []string
	stdout     io.Writer
	stderr     io.Writer
	providers  []report.Provider
	isTTY      bool
	now        func() time.Time
	cacheDir   string
	configPath string
	bgRefresh  func(timeout time.Duration, providerIDs []string)
}

func defaultProviders() []report.Provider {
	return []report.Provider{
		agy.New(),
		claude.New(),
		codex.New(),
		opencodego.New(),
	}
}

func isCharDevice(f *os.File) bool {
	if f == nil {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}

type cliOpts struct {
	jsonOut    bool
	tableOut   bool
	lineOut    bool
	verbose    bool
	timeout    time.Duration
	hasTimeout bool
	maxAge     time.Duration
	hasMaxAge  bool
	swr        bool
	bgRefresh  bool
	below      float64
	hasBelow   bool
	watch      time.Duration
	noColor    bool
	debug      bool
	showVer    bool
	showHelp   bool
	providers  []string
}

func parseArgs(args []string) (cliOpts, error) {
	opts := cliOpts{
		timeout: 8 * time.Second,
	}

	endOfFlags := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !endOfFlags && arg == "--" {
			endOfFlags = true
			continue
		}
		if !endOfFlags && strings.HasPrefix(arg, "-") && arg != "-" {
			name := arg
			val := ""
			hasEq := false
			if idx := strings.IndexByte(arg, '='); idx != -1 {
				name = arg[:idx]
				val = arg[idx+1:]
				hasEq = true
			}
			switch name {
			case "--json":
				if hasEq {
					return opts, fmt.Errorf("flag %s does not take a value", name)
				}
				opts.jsonOut = true
			case "--table":
				if hasEq {
					return opts, fmt.Errorf("flag %s does not take a value", name)
				}
				opts.tableOut = true
			case "--line":
				if hasEq {
					return opts, fmt.Errorf("flag %s does not take a value", name)
				}
				opts.lineOut = true
			case "-v", "--verbose":
				if hasEq {
					return opts, fmt.Errorf("flag %s does not take a value", name)
				}
				opts.verbose = true
			case "--swr", "--stale-while-revalidate":
				if hasEq {
					return opts, fmt.Errorf("flag %s does not take a value", name)
				}
				opts.swr = true
			case "--bg-refresh":
				if hasEq {
					return opts, fmt.Errorf("flag %s does not take a value", name)
				}
				opts.bgRefresh = true
			case "--no-color":
				if hasEq {
					return opts, fmt.Errorf("flag %s does not take a value", name)
				}
				opts.noColor = true
			case "--debug":
				if hasEq {
					return opts, fmt.Errorf("flag %s does not take a value", name)
				}
				opts.debug = true
			case "--version":
				if hasEq {
					return opts, fmt.Errorf("flag %s does not take a value", name)
				}
				opts.showVer = true
			case "-h", "--help":
				if hasEq {
					return opts, fmt.Errorf("flag %s does not take a value", name)
				}
				opts.showHelp = true
			case "--timeout":
				if !hasEq {
					if i+1 >= len(args) {
						return opts, fmt.Errorf("flag --timeout requires a duration")
					}
					i++
					val = args[i]
				}
				d, err := time.ParseDuration(val)
				if err != nil || d <= 0 {
					return opts, fmt.Errorf("invalid --timeout %q", val)
				}
				opts.timeout = d
				opts.hasTimeout = true
			case "--max-age":
				if !hasEq {
					if i+1 >= len(args) {
						return opts, fmt.Errorf("flag --max-age requires a duration")
					}
					i++
					val = args[i]
				}
				d, err := time.ParseDuration(val)
				if err != nil || d < 0 {
					return opts, fmt.Errorf("invalid --max-age %q", val)
				}
				opts.maxAge = d
				opts.hasMaxAge = true
			case "--watch":
				if !hasEq {
					if i+1 >= len(args) {
						return opts, fmt.Errorf("flag --watch requires a duration")
					}
					i++
					val = args[i]
				}
				d, err := time.ParseDuration(val)
				if err != nil || d <= 0 {
					return opts, fmt.Errorf("invalid --watch %q", val)
				}
				opts.watch = d
			case "--below":
				if !hasEq {
					if i+1 >= len(args) {
						return opts, fmt.Errorf("flag --below requires a percentage (0-100)")
					}
					i++
					val = args[i]
				}
				pct, err := strconv.ParseFloat(strings.TrimSuffix(val, "%"), 64)
				if err != nil || pct < 0 || pct > 100 {
					return opts, fmt.Errorf("invalid --below %q (expected 0-100)", val)
				}
				opts.below = pct
				opts.hasBelow = true
			default:
				return opts, fmt.Errorf("unknown flag: %s", name)
			}
			continue
		}

		canonical, ok := normalizeProvider(arg)
		if !ok {
			return opts, fmt.Errorf("unknown provider: %s (expected agy, claude, codex, opencode-go)", arg)
		}
		opts.providers = append(opts.providers, canonical)
	}

	return opts, nil
}

func normalizeProvider(name string) (string, bool) {
	switch name {
	case "agy", "claude", "codex", "opencode-go":
		return name, true
	case "go":
		return "opencode-go", true
	default:
		return "", false
	}
}

func applyConfigDefaults(opts *cliOpts, cfg config.Config) error {
	if !opts.hasTimeout && cfg.Timeout > 0 {
		opts.timeout = cfg.Timeout
	}
	if !opts.hasMaxAge && cfg.HasMaxAge {
		opts.maxAge = cfg.MaxAge
	}
	if len(opts.providers) == 0 && len(cfg.Providers) > 0 {
		for _, p := range cfg.Providers {
			canonical, ok := normalizeProvider(p)
			if !ok {
				return fmt.Errorf("unknown provider in config: %s (expected agy, claude, codex, opencode-go)", p)
			}
			opts.providers = append(opts.providers, canonical)
		}
	}
	if !opts.jsonOut && !opts.tableOut && !opts.lineOut && !opts.verbose && cfg.Format != "" {
		switch cfg.Format {
		case "json":
			opts.jsonOut = true
		case "table":
			opts.tableOut = true
		case "line":
			opts.lineOut = true
		}
	}
	return nil
}

func run(args []string, stdout, stderr io.Writer, allProviders []report.Provider, isTTY bool, now func() time.Time, cacheDir string) int {
	return runWithEnv(context.Background(), runEnv{
		args:      args,
		stdout:    stdout,
		stderr:    stderr,
		providers: allProviders,
		isTTY:     isTTY,
		now:       now,
		cacheDir:  cacheDir,
	})
}

func runWithEnv(ctx context.Context, env runEnv) int {
	opts, err := parseArgs(env.args)
	if err != nil {
		fmt.Fprintf(env.stderr, "tokleft: %v\n", err)
		return 2
	}
	if opts.showHelp {
		fmt.Fprint(env.stdout, usageText)
		return 0
	}
	if opts.showVer {
		fmt.Fprintf(env.stdout, "tokleft %s\n", resolvedVersion())
		return 0
	}

	cfg, err := config.Load(env.configPath)
	if err != nil {
		fmt.Fprintf(env.stderr, "tokleft: config: %v\n", err)
		return 2
	}
	if err := applyConfigDefaults(&opts, cfg); err != nil {
		fmt.Fprintf(env.stderr, "tokleft: %v\n", err)
		return 2
	}

	selected := selectProviders(env.providers, opts.providers)

	var debugMu sync.Mutex
	debugLog := func(provider, label string, raw []byte) {
		debugMu.Lock()
		defer debugMu.Unlock()
		fmt.Fprintf(env.stderr, "[debug] %s (%s): %s\n", provider, label, redact.Redact(raw))
	}
	if opts.debug {
		report.DebugHook = debugLog
		defer func() { report.DebugHook = nil }()
	}

	store := cache.New(env.cacheDir, env.now)

	mode := render.ModeLine
	if opts.jsonOut {
		mode = render.ModeJSON
	} else if opts.tableOut {
		mode = render.ModeTable
	} else if opts.verbose && !opts.lineOut {
		mode = render.ModeTable
	}

	useColor := env.isTTY && !opts.noColor && os.Getenv("NO_COLOR") == ""

	runOnce := func() (bytes.Buffer, bool, error) {
		reports, needRefresh := fetchReports(ctx, selected, store, opts, env.now, debugLog)
		if len(needRefresh) > 0 && env.bgRefresh != nil {
			env.bgRefresh(opts.timeout, needRefresh)
		}

		hasError := false
		for _, r := range reports {
			if r.Error != "" {
				hasError = true
				break
			}
		}

		if opts.bgRefresh {
			return bytes.Buffer{}, hasError, nil
		}

		if opts.hasBelow {
			reports = filterBelow(reports, opts.below)
		}

		var buf bytes.Buffer
		err := render.Render(&buf, reports, render.Options{
			Mode:    mode,
			Verbose: opts.verbose,
			Color:   useColor,
			Now:     env.now,
		})
		return buf, hasError, err
	}

	if opts.watch > 0 && !opts.bgRefresh {
		for {
			buf, _, renderErr := runOnce()
			if renderErr != nil {
				fmt.Fprintf(env.stderr, "tokleft: render: %v\n", renderErr)
				return 1
			}
			if env.isTTY {
				_, _ = io.WriteString(env.stdout, "\033[H\033[2J")
			}
			_, _ = env.stdout.Write(buf.Bytes())
			if env.isTTY && mode != render.ModeJSON {
				footer := fmt.Sprintf("\nUpdated %s · every %s · Ctrl+C to quit\n", env.now().Format("15:04:05"), opts.watch)
				if useColor {
					footer = "\033[2m" + footer + "\033[0m"
				}
				_, _ = io.WriteString(env.stdout, footer)
			}

			select {
			case <-ctx.Done():
				return 0
			case <-time.After(opts.watch):
			}
		}
	}

	buf, hasError, renderErr := runOnce()
	if renderErr != nil {
		fmt.Fprintf(env.stderr, "tokleft: render: %v\n", renderErr)
		return 1
	}
	if !opts.bgRefresh {
		_, _ = env.stdout.Write(buf.Bytes())
	}

	if hasError {
		return 1
	}
	return 0
}

func selectProviders(allProviders []report.Provider, requested []string) []report.Provider {
	byID := make(map[string]report.Provider, len(allProviders))
	for _, p := range allProviders {
		byID[p.ID()] = p
	}

	var selected []report.Provider
	if len(requested) > 0 {
		seen := make(map[string]bool, len(requested))
		for _, id := range requested {
			if seen[id] {
				continue
			}
			seen[id] = true
			if p, ok := byID[id]; ok {
				selected = append(selected, p)
			}
		}
		return selected
	}

	for _, p := range allProviders {
		if p.Detect() {
			selected = append(selected, p)
		}
	}
	return selected
}

func fetchReports(
	parentCtx context.Context,
	selected []report.Provider,
	store *cache.Store,
	opts cliOpts,
	now func() time.Time,
	debugLog func(provider, label string, raw []byte),
) ([]report.Report, []string) {
	reports := make([]report.Report, len(selected))
	var (
		wg          sync.WaitGroup
		bgMu        sync.Mutex
		needRefresh []string
	)

	for i, p := range selected {
		wg.Add(1)
		go func(idx int, prov report.Provider) {
			defer wg.Done()

			start := time.Now()
			sourceTag := "live"
			defer func() {
				if opts.debug {
					debugLog(prov.ID(), "timing", []byte(fmt.Sprintf("%dms (source=%s)", time.Since(start).Milliseconds(), sourceTag)))
				}
			}()

			if opts.maxAge > 0 && !opts.bgRefresh {
				if cached, ok := store.Get(prov.ID(), opts.maxAge); ok {
					if cached.Provider == "" {
						cached.Provider = prov.ID()
					}
					sourceTag = "cache"
					reports[idx] = cached
					return
				}
			}

			if opts.swr && !opts.bgRefresh {
				if stale, ok := store.GetStale(prov.ID(), cache.DefaultStaleMaxAge); ok {
					if stale.Provider == "" {
						stale.Provider = prov.ID()
					}
					sourceTag = "swr-cache"
					reports[idx] = stale
					bgMu.Lock()
					needRefresh = append(needRefresh, prov.ID())
					bgMu.Unlock()
					return
				}
			}

			ctx, cancel := context.WithTimeout(parentCtx, opts.timeout)
			defer cancel()

			unlock, lockErr := store.Lock(ctx, prov.ID())
			if lockErr == nil {
				defer unlock()
				if opts.maxAge > 0 && !opts.bgRefresh {
					if cached, ok := store.Get(prov.ID(), opts.maxAge); ok {
						if cached.Provider == "" {
							cached.Provider = prov.ID()
						}
						sourceTag = "cache-after-lock"
						reports[idx] = cached
						return
					}
				}
			}

			rep, fetchErr := prov.Fetch(ctx)
			if fetchErr != nil || rep.Error != "" {
				if !opts.bgRefresh {
					if stale, ok := store.GetStale(prov.ID(), cache.DefaultStaleMaxAge); ok {
						if stale.Provider == "" {
							stale.Provider = prov.ID()
						}
						sourceTag = "stale-fallback"
						reports[idx] = stale
						return
					}
				}
				sourceTag = "error"
				if fetchErr != nil {
					rep = report.Report{
						Provider:  prov.ID(),
						Error:     formatFetchError(prov.ID(), fetchErr, ctx.Err(), opts.timeout),
						FetchedAt: now(),
					}
				} else if rep.Provider == "" {
					rep.Provider = prov.ID()
				}
				reports[idx] = rep
				return
			}

			if rep.Provider == "" {
				rep.Provider = prov.ID()
			}
			if rep.FetchedAt.IsZero() {
				rep.FetchedAt = now()
			}
			if !rep.Stale {
				_ = store.Put(prov.ID(), rep)
			} else {
				sourceTag = "provider-fallback"
			}
			reports[idx] = rep
		}(i, p)
	}
	wg.Wait()
	return reports, needRefresh
}

func filterBelow(reports []report.Report, threshold float64) []report.Report {
	var out []report.Report
	for _, r := range reports {
		if r.Error != "" {
			out = append(out, r)
			continue
		}
		for _, w := range r.Windows {
			if w.Limited || w.LeftPct < threshold {
				out = append(out, r)
				break
			}
		}
	}
	return out
}

func formatFetchError(providerID string, err error, ctxErr error, timeout time.Duration) string {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctxErr, context.DeadlineExceeded) {
		return fmt.Sprintf("timed out after %s", timeout)
	}
	return strings.TrimPrefix(err.Error(), providerID+": ")
}
