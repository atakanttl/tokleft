// Package bin locates agent CLIs. Callers like Herdr mods, launchd or cron often
// run with a minimal PATH that lacks installer-specific directories, so after
// PATH we try each tool's standard install locations under $HOME.
package bin

import (
	"os"
	"os/exec"
	"path/filepath"
)

// fallbacks lists standard install locations, relative to $HOME.
var fallbacks = map[string][]string{
	"agy":      {".local/bin/agy"},
	"claude":   {".local/bin/claude", ".claude/local/claude"},
	"codex":    {".local/bin/codex"},
	"opencode": {".opencode/bin/opencode", ".local/bin/opencode"},
}

// Find returns the path to name: from PATH first, then known install locations.
func Find(name string) (string, error) {
	p, err := exec.LookPath(name)
	if err == nil {
		return p, nil
	}
	home, herr := os.UserHomeDir()
	if herr != nil {
		return "", err
	}
	for _, rel := range fallbacks[name] {
		cand := filepath.Join(home, rel)
		if st, serr := os.Stat(cand); serr == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return cand, nil
		}
	}
	return "", err
}
