//go:build !unix

package cache

import "context"

// Lock is a no-op on non-Unix platforms.
func (s *Store) Lock(_ context.Context, _ string) (func(), error) {
	return func() {}, nil
}
