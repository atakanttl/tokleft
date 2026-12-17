// Command tokleft shows remaining plan quota across agy, Claude Code, Codex, and OpenCode Go.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/atakanttl/tokleft/internal/cache"
	"github.com/atakanttl/tokleft/internal/provider/agy"
	"github.com/atakanttl/tokleft/internal/provider/claude"
	"github.com/atakanttl/tokleft/internal/provider/codex"
	"github.com/atakanttl/tokleft/internal/provider/opencodego"
	"github.com/atakanttl/tokleft/internal/redact"
	"github.com/atakanttl/tokleft/internal/render"
	"github.com/atakanttl/tokleft/internal/report"
)

var version = "0.1.0"

const usageText = `tokleft — show remaining plan quota across coding agents

Usage:
  tokleft [flags] [PROVIDER...]

Providers:
  agy, claude, codex, opencode-go (alias: go)

Flags:
  --table              Output full table with progress bars and reset times
  --line               Output one-line summary (default)
  --json               Output normalized JSON
  -v, --verbose        Show full table with every window uncollapsed
  --timeout DURATION   Per-provider timeout (default 8s)
  --max-age DURATION   Use cached result if written within DURATION (default 0)
  --no-color           Disable ANSI colors (also honors NO_COLOR)
  --debug              Print redacted raw provider responses to stderr
  --version            Print version and exit
  -h, --help           Show this help and exit
`

func main() {
	code := run(
		os.Args[1:],
		os.Stdout,
		os.Stderr,
		defaultProviders(),
		isCharDevice(os.Stdout),
		time.Now,
		cache.DefaultDir(),
	)
	os.Exit(code)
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
	jsonOut   bool
	tableOut  bool
	lineOut   bool
	verbose   bool
	timeout   time.Duration
	maxAge    time.Duration
	noColor   bool
	debug     bool
	showVer   bool
	showHelp  bool
	providers []string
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

func run(args []string, stdout, stderr io.Writer, allProviders []report.Provider, isTTY bool, now func() time.Time, cacheDir string) int {
	opts, err := parseArgs(args)
	if err != nil {
		fmt.Fprintf(stderr, "tokleft: %v\n", err)
		return 2
	}
	if opts.showHelp {
		fmt.Fprint(stdout, usageText)
		return 0
	}
	if opts.showVer {
		fmt.Fprintf(stdout, "tokleft %s\n", version)
		return 0
	}

	byID := make(map[string]report.Provider, len(allProviders))
	for _, p := range allProviders {
		byID[p.ID()] = p
	}

	var selected []report.Provider
	if len(opts.providers) > 0 {
		seen := make(map[string]bool, len(opts.providers))
		for _, id := range opts.providers {
			if seen[id] {
				continue
			}
			seen[id] = true
			if p, ok := byID[id]; ok {
				selected = append(selected, p)
			}
		}
	} else {
		for _, p := range allProviders {
			if p.Detect() {
				selected = append(selected, p)
			}
		}
	}

	if opts.debug {
		var mu sync.Mutex
		report.DebugHook = func(provider, label string, raw []byte) {
			mu.Lock()
			defer mu.Unlock()
			fmt.Fprintf(stderr, "[debug] %s (%s): %s\n", provider, label, redact.Redact(raw))
		}
		defer func() { report.DebugHook = nil }()
	}

	store := cache.New(cacheDir, now)

	reports := make([]report.Report, len(selected))
	var wg sync.WaitGroup
	for i, p := range selected {
		wg.Add(1)
		go func(idx int, prov report.Provider) {
			defer wg.Done()

			if opts.maxAge > 0 {
				if cached, ok := store.Get(prov.ID(), opts.maxAge); ok {
					if cached.Provider == "" {
						cached.Provider = prov.ID()
					}
					reports[idx] = cached
					return
				}
			}

			ctx, cancel := context.WithTimeout(context.Background(), opts.timeout)
			defer cancel()

			rep, fetchErr := prov.Fetch(ctx)
			if fetchErr != nil || rep.Error != "" {
				if stale, ok := store.GetStale(prov.ID(), cache.DefaultStaleMaxAge); ok {
					if stale.Provider == "" {
						stale.Provider = prov.ID()
					}
					reports[idx] = stale
					return
				}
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
			_ = store.Put(prov.ID(), rep)
			reports[idx] = rep
		}(i, p)
	}
	wg.Wait()

	hasError := false
	for _, r := range reports {
		if r.Error != "" {
			hasError = true
			break
		}
	}

	mode := render.ModeLine
	if opts.jsonOut {
		mode = render.ModeJSON
	} else if opts.tableOut {
		mode = render.ModeTable
	} else if opts.verbose && !opts.lineOut {
		mode = render.ModeTable
	}

	useColor := isTTY && !opts.noColor && os.Getenv("NO_COLOR") == ""

	if err := render.Render(stdout, reports, render.Options{
		Mode:    mode,
		Verbose: opts.verbose,
		Color:   useColor,
		Now:     now,
	}); err != nil {
		fmt.Fprintf(stderr, "tokleft: render: %v\n", err)
		return 1
	}

	if hasError {
		return 1
	}
	return 0
}

func formatFetchError(providerID string, err error, ctxErr error, timeout time.Duration) string {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctxErr, context.DeadlineExceeded) {
		return fmt.Sprintf("timed out after %s", timeout)
	}
	return strings.TrimPrefix(err.Error(), providerID+": ")
}
