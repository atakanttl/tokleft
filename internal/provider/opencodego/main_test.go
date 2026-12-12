package opencodego

import (
	"os"
	"testing"
)

// TestMain points HOME at an empty temp dir so tests never see the real
// machine's credentials or agent binaries (bin.Find falls back to $HOME paths).
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "tokleft-test-home-")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home)
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
