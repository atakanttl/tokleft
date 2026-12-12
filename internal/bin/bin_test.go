package bin

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindPathThenFallback(t *testing.T) {
	home := t.TempDir()
	pathDir := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", pathDir)

	if _, err := Find("opencode"); err == nil {
		t.Fatal("expected not found")
	}

	fb := filepath.Join(home, ".opencode", "bin", "opencode")
	if err := os.MkdirAll(filepath.Dir(fb), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fb, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := Find("opencode"); err != nil || got != fb {
		t.Fatalf("fallback: got %q, %v", got, err)
	}

	onPath := filepath.Join(pathDir, "opencode")
	if err := os.WriteFile(onPath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := Find("opencode"); err != nil || got != onPath {
		t.Fatalf("PATH should win: got %q, %v", got, err)
	}
}

func TestFindSkipsNonExecutable(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", t.TempDir())
	fb := filepath.Join(home, ".local", "bin", "agy")
	_ = os.MkdirAll(filepath.Dir(fb), 0o755)
	_ = os.WriteFile(fb, []byte("x"), 0o644)
	if _, err := Find("agy"); err == nil {
		t.Fatal("non-executable file must not match")
	}
}
