# tokleft — design document

> A small CLI that shows how much of your plan quota you have left in your coding agents.
> Supported: **agy** (Antigravity CLI), **Claude Code**, **Codex**, **OpenCode Go**. Nothing else.

Status: draft · Owner: @atakantatli

---

## 1. Goals

- One command, `tokleft`, that prints the remaining quota for each window (5-hour, weekly, monthly) for each supported tool, plus when each window resets.
- Uses each tool's **existing login**. No new sign-ins, no API keys to paste in.
- Fast. All providers are queried in parallel, and the total time is bounded by the slowest one (about 2.3 s today, from `agy`).
- Machine-readable output (`--json`) and a one-line mode for statuslines and tmux.
- Read-only and safe. Credentials are never printed, written, cached, or refreshed.

## 2. Non-goals

- Tools other than the four above (Copilot, Gemini CLI, Cursor, etc.).
- Historical token accounting or cost reports. `ccusage`, `opencode stats`, and similar tools already do this.
- A menu-bar or GUI app. CodexBar already exists for that.
- Running a daemon, polling, notifications, or alerts.
- Logging in, refreshing tokens, or managing accounts.

## 3. Key finding: nobody exposes "tokens left"

None of the four services reports remaining **tokens**. Each one reports **% of a time window used (or remaining)** and a **reset time**, and the underlying unit varies: cost-weighted tokens for agy and OpenCode Go, and opaque units for Claude and Codex. So `tokleft` shows **% left per window plus a reset countdown**. This is the only number that is honest and comparable across the four tools.

## 4. User experience

### 4.1 Default output

```text
$ tokleft
TOOL         WINDOW               LEFT              RESETS
agy          5h                   ██████████ 100%   —
             weekly (Gemini)      ███▌······  35%   in 7h 19m
claude       5h                   █████████▊  97%   in 3h 40m
             weekly               ████▉·····  49%   in 3d 15h
codex        5h                   ███████▌··  75%   in 2h 54m
             weekly               ███████▊··  78%   in 6d 9h
             ↳ 1 free limit reset available
opencode-go  5h                   ██████████ 100%   —
             weekly               ████████··  81%   in 1d 0h
             monthly              █████████·  91%   in 24d 13h
```

- `—` means the window hasn't started yet (no usage in it), so there is no reset time.
- **Tightest window only (default).** For each tool and each window kind (5h, weekly, monthly), the table shows only the window with the **least left**. This collapses agy's two model groups into one 5h row and one weekly row. A collapsed row is tagged with the group it came from (`weekly (Gemini)`) unless every group has the same value. On a tie, the window with a reset time wins, then the first one listed. `-v` shows every window:

  ```text
  $ tokleft -v agy
  TOOL         WINDOW               LEFT              RESETS
  agy          Gemini · 5h          ██████████ 100%   —
               Gemini · weekly      ███▌······  35%   in 7h 19m
               Claude/GPT · 5h      ██████████ 100%   —
               Claude/GPT · weekly  ██████████ 100%   —
  ```

  The same rule applies to Claude's model-scoped weekly limits and to Codex limit IDs, so every tool behaves the same way. Collapsing only affects display: `--json` always includes every window.
- Colors follow Claude's own meter thresholds, applied to *used* %: normal below 75%, yellow from 75%, red from 90% or when the limit is reached.
- A row whose data didn't come from a live query gets a dim suffix such as `(cached 14m ago)`.
- A provider that fails shows one row with the reason, for example `claude  not logged in — run 'claude'`. Other providers still render.

### 4.2 Flags

```text
tokleft [PROVIDER...]        # default: all four; e.g. `tokleft codex claude`
  --json                     # normalized JSON (schema in §6)
  --line                     # one line, 5h and weekly % left per tool (see below)
  -v, --verbose              # show every window, without collapsing (see §4.1)
  --timeout DURATION         # per-provider timeout (default 8s)
  --max-age DURATION         # use cached result if written within DURATION (default 0)
  --no-color                 # also honored: NO_COLOR env var, non-TTY stdout
  --debug                    # print raw (redacted) provider responses to stderr
  --version, --help
```

Provider names are `agy`, `claude`, `codex`, and `opencode-go` (alias `go`).

`--line` prints the **5h and weekly** % left for each tool, using the same tightest-window rule:

```text
$ tokleft --line
agy 5h 100% wk 35% │ claude 5h 97% wk 49% │ codex 5h 75% wk 78% │ go 5h 100% wk 81%
```

- Monthly windows (OpenCode Go only) are left out of `--line`. Use the table or `--json` to see them.
- A missing window prints `–`. A failed provider prints `<tool> err`. A stale (cached) value gets a `~` prefix, e.g. `~49%`.
- A limited window prints in red. Without color it gets a `!` suffix (`0%!`).
- `-v` has no effect with `--line`.

### 4.3 Exit codes

| Code | Meaning |
| ---- | ------- |
| 0 | Every requested provider returned data (live or cached) |
| 1 | At least one requested provider failed. Others still printed |
| 2 | Bad usage (unknown flag or provider) |

Providers that aren't installed are **skipped silently** when no providers are named explicitly. They are an error only when requested by name.

## 5. Architecture

```text
main ──► parse flags ──► select providers ──► run all in parallel (ctx w/ timeout)
                                                   │
                     ┌──────────┬──────────┬───────┴─────┐
                     ▼          ▼          ▼             ▼
                    agy       claude     codex      opencode-go
                     │          │          │             │
                     └──────────┴────┬─────┴─────────────┘
                                     ▼
                          []Report (normalized)
                                     ▼
                     render: table | --line | --json
```

```go
type Provider interface {
    ID() string                                  // "agy", "claude", ...
    Detect() bool                                // installed / has state on disk
    Fetch(ctx context.Context) (Report, error)
}
```

Each provider has a **primary source** (live and authoritative) and, where possible, a **fallback source** (local and possibly stale). If the primary fails, the fallback is used and the report is marked `stale`.

### 5.1 Result caching

- **Location:** `$XDG_CACHE_HOME/tokleft/<provider-id>.json` (default `~/.cache/tokleft/`), directory `0700`, file `0600`, written atomically via temp file + rename.
- **Format:** `{"cached_at": "<RFC3339>", "report": <Report>}`. Reports contain no secrets.
- **Writes:** every successful live fetch (`Error == ""`) writes the cache, regardless of `--max-age`.
- **Hits (`--max-age DURATION`):** if a provider's cache entry was written within `DURATION`, it is returned with `Source: "cache"` and the live fetch is skipped.
- **Stale fallback:** if a live fetch fails (including timeout) and a cache entry younger than 24h exists, it is returned instead with `Stale: true`, `Source: "cache"`, the original `FetchedAt`, and `Error: ""` (exits 0).
- **Normalization & resilience:** when loading any cached report, windows whose `ResetsAt` is in the past are normalized to `UsedPct: 0`, `LeftPct: 100`, `ResetsAt: nil`, `Limited: false`. Corrupt or unreadable cache files are ignored (treated as a miss).

## 6. Normalized data model

```go
type Report struct {
    Provider  string    `json:"provider"`            // "codex"
    Plan      string    `json:"plan,omitempty"`      // "plus", "default_claude_ai", ...
    Windows   []Window  `json:"windows"`
    Notes     []string  `json:"notes,omitempty"`     // "1 free limit reset available"
    Source    string    `json:"source"`              // "live" | "cache"
    FetchedAt time.Time `json:"fetched_at"`
    Stale     bool      `json:"stale"`
    Error     string    `json:"error,omitempty"`
}

type Window struct {
    Group       string     `json:"group,omitempty"` // agy model group, codex limit id
    Kind        string     `json:"kind"`            // "5h" | "weekly" | "monthly" | raw kind
    UsedPct     float64    `json:"used_pct"`        // 0–100, canonical
    LeftPct     float64    `json:"left_pct"`        // 100 - UsedPct (convenience)
    ResetsAt    *time.Time `json:"resets_at"`       // nil = window not started
    Limited     bool       `json:"limited"`         // hard-stopped right now
}
```

Used % is the canonical value because three of the four sources report "used". agy reports a remaining fraction `f`, so `used = (1 - f) * 100`.

## 7. Providers

Each one below was verified against live accounts during design. Response excerpts have secrets and IDs removed.

### 7.1 agy (Antigravity CLI)

| | |
|---|---|
| **Primary** | `agy usage --json` (built-in subcommand, public CLI) |
| **Auth** | Handled by `agy` itself |
| **Latency** | ~2.3 s (the slowest provider) |
| **Stability** | 🟢 Public CLI flag. The JSON shape is not formally documented |
| **Fallback** | None. On failure: show the error |

Response (relevant part):

```json
{
  "status": "SUCCESS",
  "command": { "name": "usage", "data": { "groups": [
    { "name": "Gemini Models", "buckets": [
      { "id": "gemini-weekly", "window": "weekly", "remaining_fraction": 0.3497, "reset_time": "2026-12-13T05:49:38Z" },
      { "id": "gemini-5h",     "window": "5h",     "remaining_fraction": 1,      "reset_time": "2026-12-13T03:30:30Z" } ] },
    { "name": "Claude and GPT models", "buckets": [
      { "id": "3p-weekly", "window": "weekly", "remaining_fraction": 1 },
      { "id": "3p-5h",     "window": "5h",     "remaining_fraction": 1 } ] } ] } }
}
```

Mapping: one `Window` per bucket. `Group` = group name, shortened for display (`Gemini`, `Claude/GPT`). `Kind` = `window`. If `reset_time` is missing, the window hasn't started. The provider returns every group; collapsing to the tightest group happens in the renderer (§4.1).

Edge cases:

- A `status` other than `SUCCESS` is treated as an error, and the `response` text is surfaced.
- For a window that hasn't started, agy can return a `reset_time` that is always "now + 5h". Treat `remaining_fraction == 1` as "not started" and hide the reset time.
- Any non-zero exit or an unparseable output → error with `agy usage` stderr.

### 7.2 Claude Code

| | |
|---|---|
| **Primary** | `GET https://api.anthropic.com/api/oauth/usage` |
| **Auth** | Claude Code's OAuth access token, `Authorization: Bearer …`, `anthropic-beta: oauth-2025-04-20` |
| **Latency** | Single HTTPS GET |
| **Stability** | 🟡 Internal endpoint that Claude Code calls itself: the path is in its binary, and its cached copy in `~/.claude.json` has the same shape. Not publicly documented |
| **Fallback** | `cachedUsageUtilization` in `~/.claude.json`, which Claude Code writes itself. It has the same shape plus `fetchedAtMs` |

**Token lookup**, in this order. Use whichever valid token has the later `expiresAt`:

1. `$CLAUDE_CONFIG_DIR/.credentials.json`, else `~/.claude/.credentials.json` → `.claudeAiOauth.accessToken` and `.expiresAt` (ms).
2. macOS only: `security find-generic-password -s "Claude Code-credentials" -w` (same JSON). This may trigger a Keychain prompt the first time; "Always Allow" makes it silent after that.

**Never refresh the token.** Claude's refresh tokens rotate, so refreshing from `tokleft` would race with Claude Code and could sign it out. If the access token has expired: use the `~/.claude.json` cache, mark the report stale, and add a note: "open Claude Code to refresh".

Response (relevant part):

```json
{
  "five_hour": { "utilization": 3.0, "resets_at": "2026-12-13T02:10:00+00:00" },
  "seven_day": { "utilization": 51.0, "resets_at": "2026-12-16T14:00:00+00:00" },
  "limits": [
    { "kind": "session",    "group": "session", "percent_precise": 2.1,  "resets_at": "…", "severity": "normal", "scope": null },
    { "kind": "weekly_all", "group": "weekly",  "percent_precise": 50.2, "resets_at": "…", "severity": "normal", "scope": null }
  ],
  "extra_usage": { "is_enabled": false, "…": "…" },
  "meter": { "warning": 75, "critical": 90 }
}
```

Mapping:

- **Prefer `limits[]`**, the newer normalized list. It already includes model-scoped weekly limits such as Opus or Sonnet when they apply. `kind: session` → `5h`; `weekly_all` → `weekly`. Other kinds (for example a model-scoped weekly) map to `weekly (<scope>)`. Use `percent_precise`, falling back to `percent`. `severity == "limited"` (or `percent >= 100`) → `Limited`.
- **If `limits` is absent:** read the legacy keys `five_hour`, `seven_day`, `seven_day_opus`, and `seven_day_sonnet`. Skip keys that are null.
- `extra_usage.is_enabled == true` → add a note with `used_credits` / `monthly_limit`.
- Ignore the many other codename keys (`tangelo`, `amber_ladder`, …). They are null for normal accounts.
- `Plan` comes from `.oauthAccount.organizationRateLimitTier` in `~/.claude.json`.

Edge cases:

- **401:** fall back to the cache and add the "open Claude Code" note.
- **429 or 5xx:** fall back to the cache.
- **Not logged in, or API-key auth:** show `no subscription login (API key mode has no plan limits)`.

### 7.3 Codex

| | |
|---|---|
| **Primary** | `codex app-server` (stdio JSON-RPC) → method `account/rateLimits/read` |
| **Auth** | Handled by Codex itself, including token refresh |
| **Latency** | ~0.5 s including process spawn |
| **Stability** | 🟡 Official interface, but labelled `[experimental]` in `codex --help` |
| **Fallback** | The newest `token_count` event in `$CODEX_HOME/sessions/**/rollout-*.jsonl` (`payload.rate_limits`, snake_case, same fields) |

Protocol: newline-delimited JSON over stdin/stdout. Send the three messages below, read lines until `id == 2`, then kill the process:

```jsonc
→ {"id":1,"method":"initialize","params":{"clientInfo":{"name":"tokleft","version":"0.1.0"}}}
→ {"method":"initialized","params":{}}
→ {"id":2,"method":"account/rateLimits/read","params":null}
← {"id":2,"result":{
     "rateLimitsByLimitId": { "codex": {
        "primary":   { "usedPercent": 25, "windowDurationMins": 300,   "resetsAt": 1797125791 },
        "secondary": { "usedPercent": 22, "windowDurationMins": 10080, "resetsAt": 1797674090 },
        "credits":   { "hasCredits": false, "unlimited": false, "balance": "0" },
        "planType": "plus", "rateLimitReachedType": null } },
     "rateLimitResetCredits": { "availableCount": 1, "credits": [ { "title": "Full reset (Weekly + 5 hr)", "expiresAt": 1798258794 } ] } }}
```

Mapping:

- Iterate `rateLimitsByLimitId` (falling back to the single `rateLimits`). Each `primary` and `secondary` becomes a `Window`.
- `Kind` comes from `windowDurationMins`: `300` → `5h`, `10080` → `weekly`, anything else → `Nh`/`Nd`.
- `Group` = `limitName ?? limitId`. Hide it when the only limit ID is `codex`.
- `resetsAt` is in **unix seconds**. `rateLimitReachedType != null` → `Limited`.
- Notes: `credits.hasCredits` → "credits: <balance>". `rateLimitResetCredits.availableCount > 0` → "N free limit reset(s) available".

Edge cases:

- If `codex` is not on PATH, or the app-server errors or times out, use the session-file fallback. Pick the newest file by mtime and scan it backwards for the last line containing `"rate_limits"`. Report age = event `timestamp`.
- When using the fallback, any window whose `resets_at` has already passed is shown as `100%` left with "reset since last seen". The fallback can't know about usage after the reset.
- **API-key auth:** the RPC returns no rate limits. Show `API key mode — no plan limits`.

### 7.4 OpenCode Go

| | |
|---|---|
| **Primary** | `GET https://opencode.ai/inference/go/v1/usage` |
| **Auth** | `Authorization: Bearer <token>`. Both a Go API key and OpenCode's stored console OAuth token work (verified) |
| **Latency** | Single HTTPS GET |
| **Stability** | 🟢 **Publicly documented** ([docs › Go › Usage](https://opencode.ai/docs/go/#usage)) |
| **Fallback** | None |

**Token lookup**, in this order:

1. `$OPENCODE_API_KEY`, if set.
2. `opencode auth export` (public CLI, ~60 ms) → the JSON array entry with `integrationID == "opencode"` and `active == true` → `value.access` (OAuth) or `value.key`. If `value.expires` (ms) has passed, show "token expired — open opencode to refresh". Don't refresh.

Don't read `~/.local/share/opencode/opencode.db` directly. `auth export` is the stable contract.

Request headers: send `User-Agent: tokleft/<version>`. The Go docs ask clients to identify themselves.

Response:

```json
{ "usage": {
  "rolling": { "status": "ok", "percent": 0,  "resetsAt": "2026-12-13T03:31:10.876Z" },
  "weekly":  { "status": "ok", "percent": 19, "resetsAt": "2026-12-14T00:00:00.000Z" },
  "monthly": { "status": "ok", "percent": 9,  "resetsAt": "2027-01-06T12:39:55.000Z" } } }
```

Mapping: `rolling` → `5h`, `weekly` → `weekly`, `monthly` → `monthly`. `percent` is the used %. `status == "rate-limited"` → `Limited`. For `rolling` with `percent == 0`, hide the reset time: per the docs it is always "now + 5h" before the window starts.

Edge cases:

- **401:** "not signed in — run `opencode` and `/connect` OpenCode".
- **403 with `EntitlementError`:** show `error.message` verbatim, e.g. "OpenCode Go subscription required.".

## 8. Security and privacy

- **Tokens never leave the process** except as the `Authorization` header to the **same vendor that issued them**: Anthropic token → `api.anthropic.com`, OpenCode token → `opencode.ai`. agy and Codex never hand tokens to `tokleft` at all.
- Tokens are never printed, logged, or written to disk. `--debug` passes everything through a redactor: it removes the `Authorization` header and masks `eyJ…`, `sk-…`, and long base64 strings.
- No token refresh (see §7.2 for why).
- No telemetry. The only network calls are the two HTTP endpoints above, plus whatever `agy` and `codex` do internally.
- Credential files are opened read-only. The only Keychain call is the read-only `security find-generic-password`.

## 9. Implementation

- **Language:** Go, stdlib only. This gives a single static binary, matches `~/code/relay`, and starts fast. No SQLite dependency, because OpenCode goes through `auth export`.
- **Layout:**

  ```text
  tokleft/
    cmd/tokleft/main.go          # flags, provider selection, exit codes
    internal/report/             # Report/Window types, helpers (window labels, durations)
    internal/provider/agy/
    internal/provider/claude/
    internal/provider/codex/
    internal/provider/opencodego/
    internal/render/             # table, line, json; color + bars; tightest-window collapse
    internal/redact/
    testdata/<provider>/*.json   # captured, scrubbed fixtures
  ```

- **Concurrency:** one goroutine per provider and an `errgroup`-style fan-in. Each provider gets `context.WithTimeout(--timeout)`. Subprocesses use `exec.CommandContext` so they are killed on timeout.
- **Testability seams:**
  - Every HTTP base URL can be overridden by an env var (`TOKLEFT_CLAUDE_URL`, `TOKLEFT_OPENCODE_URL`) so tests can point at `httptest`.
  - Binaries are found via PATH first, then each tool's standard install location (`internal/bin`: `~/.local/bin/{agy,claude,codex}`, `~/.claude/local/claude`, `~/.opencode/bin/opencode`). Callers like cron or other tools' subprocesses often run with a minimal PATH. Tests put fake `agy`, `codex`, `opencode`, and `security` scripts on PATH, and each provider package's `TestMain` points `HOME` at an empty temp dir so the fallbacks never find real binaries or credentials.
  - Home directories come from `CLAUDE_CONFIG_DIR`, `CODEX_HOME`, and `$HOME`.
- **Parsing:** tolerant decoding. Unknown fields are ignored and missing fields become nil or skipped windows. A schema change should degrade to "fewer rows", not a crash.

## 10. Testing

- **Unit:** each provider parser against fixtures (happy path, window not started, rate-limited, null/missing fields, API-key-mode responses). Renderer golden tests for the table, `-v`, `--line`, and `--json`. Collapse tests cover ties, all-equal groups (no tag), and a limited window in one group.
- **Integration (hermetic):** fake binaries plus `httptest` servers covering timeouts, 401/403/429/5xx, expired tokens → cache fallback, and a provider that isn't installed.
- **Manual smoke:** `tokleft --debug` against real accounts before each release.

## 11. Risks

| Risk | Likelihood | Mitigation |
| ---- | ---------- | ---------- |
| Claude `/api/oauth/usage` changes or gets locked down | Medium | Fall back to the `~/.claude.json` cache. Tolerant parsing. Isolated in one package |
| Codex `app-server` protocol changes (it's experimental) | Medium | Session-file fallback reads the same data |
| `agy usage --json` shape drifts | Low–Med | Tolerant parsing. On parse failure, show the raw tab-separated text output |
| Keychain prompt annoys the user on macOS | Low | Try `~/.claude/.credentials.json` first. "Always Allow" works after that |
| Unexpected load on vendor endpoints | Low | One request per invocation, no polling. Document a minimum interval for statusline use |

## 12. Later (not v1)

- `--watch` mode that re-renders every N seconds.
- Showing Claude's `seven_day_breakdown` (Claude Code vs chat share).

## 13. Decisions

1. **Name:** `tokleft`.
2. **Collapsing:** by default, show only the tightest window per tool and window kind; `-v` expands. This applies to all tools, not just agy (§4.1).
3. **`--line`:** shows both the 5h and weekly windows for each tool (§4.2).
