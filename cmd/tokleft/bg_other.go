//go:build !unix

package main

import (
	"os"
	"os/exec"
	"time"
)

func spawnBackgroundRefresh(timeout time.Duration, providerIDs []string) {
	if len(providerIDs) == 0 {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	args := make([]string, 0, len(providerIDs)+3)
	args = append(args, "--bg-refresh", "--timeout", timeout.String())
	args = append(args, providerIDs...)

	cmd := exec.Command(exe, args...)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	_ = cmd.Start()
}
