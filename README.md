# tokleft

How much quota is left in your coding agents, from one command.

`tokleft` shows the % remaining in each usage window (5-hour, weekly, monthly) for **agy** (Antigravity CLI), **Claude Code**, **Codex** and **OpenCode Go**, with countdowns to each reset. It uses the logins you already have and only reads data.

```text
$ tokleft
agy 5h 100% wk 35%(G) │ claude 5h 94% wk 49% │ codex 5h 65% wk 76% │ go 5h 100% wk 81%

$ tokleft --table
TOOL         WINDOW               LEFT              RESETS
agy          5h                   ██████████ 100%   —
             weekly (Gemini)      ███▌······  35%   in 7h 6m
claude       5h                   █████████▍  94%   in 3h 26m
             weekly               ████▉·····  49%   in 3d 15h
codex        5h                   ██████▌···  65%   in 2h 53m
             weekly               ███████▋··  76%   in 6d 11h
             ↳ 1 free limit reset available
opencode-go  5h                   ██████████ 100%   —
             weekly               ████████▏·  81%   in 1d 1h
             monthly              █████████▏  91%   in 24d 13h
```

## Why percentages, not tokens?

None of these services reports remaining *tokens*. Each one reports how much of a time window you've used and when that window resets. The underlying unit differs per vendor, so % left is the only number you can compare across all four.

## Install

```sh
go install github.com/atakanttl/tokleft/cmd/tokleft@latest
```

Or from a clone:

```sh
make install   # builds and copies to ~/.local/bin/tokleft
```

Requires Go 1.24+. There are no third-party dependencies.

## Usage

```text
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
```

With no providers named, `tokleft` checks every tool you have installed and silently skips the rest. All tools are queried in parallel.

### Examples

```sh
tokleft                         # one-line summary of everything installed
tokleft --table                 # full table with progress bars and reset times
tokleft --table --watch 30s     # live-updating table
tokleft codex claude            # only these
tokleft -v agy                  # full table with every window, including agy's per-model-group limits
tokleft --below 25              # only print tools running low (<25% left or limited)
tokleft --json                  # full, uncollapsed data for scripts
```

### Reading the output

- **`—`**: the window hasn't started yet (no usage), so there's no reset time.
- **Colors** are based on *used* %: yellow from 75%, red from 90% or when the limit is hit.
- **Collapsing:** by default, each tool shows only its tightest window (least left) for each window type. agy's two model groups therefore become one 5h row and one weekly row, tagged with the group they came from (`weekly (Gemini)` in table mode, `35%(G)` in one-line mode). Use `-v` to see everything.
- **`(cached 14m ago)`** / **`~49%`**: the live query failed (or `--swr` returned a cached value while refreshing), so this is the last known value.
- In one-line mode (default), `!` marks a limit that has been reached when colors are off, low (<15%) or limited windows include a short reset countdown (e.g. `0%!(42m)`), and a failed tool shows `err`.

### Statuslines and scripts

Calling `tokleft` takes about 2 s, mostly because `agy` is slow. For statuslines, combine `--max-age` with `--swr` (`--stale-while-revalidate`) so every call returns instantly from cache and refreshes in the background when expired:

```sh
tokleft --max-age 60s --swr
```

Per-provider lockfiles prevent concurrent invocations from spawning duplicate subprocesses.

### Exit codes

| Code | Meaning |
| ---- | ------- |
| 0 | Every requested tool returned data (live or cached) |
| 1 | At least one tool failed. The others still print |
| 2 | Bad usage (unknown flag or tool) |

## How it works

| Tool | Source | Auth |
| ---- | ------ | ---- |
| agy | `agy usage --json` | handled by `agy` |
| Claude Code | `GET api.anthropic.com/api/oauth/usage`, falling back to Claude Code's own cache in `~/.claude.json` | Claude Code's OAuth token (`~/.claude/.credentials.json` or the macOS Keychain) |
| Codex | `codex app-server` → `account/rateLimits/read`, falling back to the latest session log | handled by `codex` |
| OpenCode Go | `GET opencode.ai/inference/go/v1/usage` ([documented](https://opencode.ai/docs/go/#usage)) | `$OPENCODE_API_KEY`, else `opencode auth export` |

The Claude endpoint is internal and undocumented, and Codex's `app-server` is marked experimental. Both have local fallbacks, and parsing is tolerant: if a vendor changes its response format, you get fewer rows rather than a crash.

If a tool's binary isn't on `PATH`, `tokleft` also looks in its standard install location (`~/.local/bin`, `~/.opencode/bin`, `~/.claude/local`). This helps when it runs from cron or other tools that use a minimal `PATH`.

See [DESIGN.md](DESIGN.md) for the full spec.

### Caching

After every successful live fetch, `tokleft` saves the result to `$XDG_CACHE_HOME/tokleft/<tool>.json` (default `~/.cache/tokleft/`). These files contain usage data only, never credentials.

- `--max-age D` reuses a saved result younger than `D` and skips the live query.
- If a live query fails, a result up to 24 hours old is shown instead, marked as cached.
- A cached window whose reset time has passed shows as 100% left.

## Security

- Tokens are only ever sent to the vendor that issued them: Anthropic tokens to `api.anthropic.com`, OpenCode tokens to `opencode.ai`. `agy` and `codex` never hand their tokens to `tokleft` at all.
- Tokens are never printed, logged, cached or refreshed. Credential files are opened read-only.
- **Tokens are never refreshed, because Claude's refresh tokens rotate.** Refreshing from outside Claude Code could sign it out. If the token has expired, `tokleft` shows cached data and tells you to open Claude Code.
- `--debug` output is redacted (bearer tokens, JWTs, `sk-` keys and long secret-like strings are masked).
- On macOS, the first Keychain read may trigger a prompt. "Always Allow" makes later reads silent.

## Environment & Config

Optional defaults can be set in `$XDG_CONFIG_HOME/tokleft/config` (default `~/.config/tokleft/config`) using `key = value` lines (`providers`, `format`, `max_age`, `timeout`), overridden by `TOKLEFT_*` env vars, overridden by CLI flags.

| Variable | Effect |
| -------- | ------ |
| `TOKLEFT_PROVIDERS` | Default providers (comma or space separated) |
| `TOKLEFT_FORMAT` | Default output format (`line`, `table`, or `json`) |
| `TOKLEFT_MAX_AGE` | Default `--max-age` duration |
| `TOKLEFT_TIMEOUT` | Default `--timeout` duration |
| `OPENCODE_API_KEY` | Use this Go key instead of OpenCode's stored login |
| `CLAUDE_CONFIG_DIR` | Where Claude Code keeps its config (default `~/.claude`) |
| `CODEX_HOME` | Where Codex keeps its data (default `~/.codex`) |
| `XDG_CACHE_HOME` | Cache location (default `~/.cache`) |
| `XDG_CONFIG_HOME` | Config location (default `~/.config`) |
| `NO_COLOR` | Disable colors |

## Development

```sh
make test    # go test ./...
make vet
make build
```

Tests are hermetic. Fake CLIs are placed on `PATH`, `httptest` servers stand in for the vendor endpoints (`TOKLEFT_CLAUDE_URL`, `TOKLEFT_OPENCODE_URL`), and `HOME` points at a temp dir, so tests never touch real credentials.

## License

[MIT](LICENSE)
