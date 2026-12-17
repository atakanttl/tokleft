//go:build unix

package cache

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// Lock acquires an exclusive per-provider lock file in the cache directory,
// respecting ctx cancellation. The caller must invoke the returned unlock
// function when done.
func (s *Store) Lock(ctx context.Context, providerID string) (func(), error) {
	if s == nil || s.dir == "" || providerID == "" {
		return func() {}, nil
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return func() {}, err
	}
	path := filepath.Join(s.dir, providerID+".lock")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return func() {}, err
	}

	fd := int(f.Fd())
	for {
		err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() {
				_ = syscall.Flock(fd, syscall.LOCK_UN)
				_ = f.Close()
			}, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			_ = f.Close()
			return func() {}, err
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return func() {}, ctx.Err()
		case <-time.After(15 * time.Millisecond):
		}
	}
}
