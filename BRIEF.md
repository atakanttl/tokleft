# Subagent brief — building tokleft

You are one of four parallel subagents building `tokleft` (Go CLI). Read `DESIGN.md` fully first — it is the spec.
You are working in your own git worktree/branch. Other agents work on other packages at the same time.

## Hard rules
- **Stay in your lane.** Only create/modify files in the packages assigned to you (plus `testdata/<your-provider>/`).
  `internal/report/report.go` is a FROZEN CONTRACT — do not edit it. If you truly need a change, say so in your final message instead.
- Go 1.24, **stdlib only** (no third-party modules). Module path: `github.com/atakanttl/tokleft`.
- Each provider package exports `func New() report.Provider` (stubs already exist — replace them).
- Call `report.Debug(id, label, raw)` with each raw response (body/stdout/cache excerpt). Never pass tokens or headers.
- **Security:** never print, log, write, or commit tokens/credentials. Never refresh tokens. Credential files are read-only.
  Test fixtures in `testdata/` must be hand-written or scrubbed (no real tokens, emails, account/org IDs, UUIDs).
- You MAY run one or two live read-only probes against the real local login to verify parsing, but never echo the token.
- Make code testable via the seams in DESIGN.md §9: env-overridable base URLs (`TOKLEFT_CLAUDE_URL`, `TOKLEFT_OPENCODE_URL`),
  binaries found on PATH (tests put fake scripts on PATH via `t.Setenv("PATH", ...)`), home dirs from `CLAUDE_CONFIG_DIR`, `CODEX_HOME`, `HOME`.
- Respect `ctx` (use `exec.CommandContext`, `http.NewRequestWithContext`).
- Error strings: short, user-facing, actionable, no secrets (e.g. `not logged in — run 'claude'`).
- Tolerant JSON parsing: unknown fields ignored, missing fields → skip window, never panic.

## Definition of done
1. `gofmt -l .` is empty, `go build ./...`, `go vet ./...`, `go test ./...` all pass.
2. Unit tests cover: happy path, window-not-started, rate-limited, missing/null fields, auth failure, fallback path (where applicable).
3. Commit your work on your branch with a clear message (`git add -A && git commit -m ...`). Do not merge or push.
4. Final message: what you built, how you verified it (incl. live probe result, redacted), anything you deviated from or need changed in the contract.
