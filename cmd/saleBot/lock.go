package main

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// lockStore takes an exclusive, non-blocking flock on <store>.lock, so two
// bots can never drive one store: each would sign its own delivery for the
// same purchase. The lock lives as long as the process (or until release);
// the file itself is left in place.
func lockStore(storePath string) (release func(), err error) {
	path := storePath + ".lock"
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("store lock %s: %w", path, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("store %s is locked (%s): another saleBot is running on it", storePath, path)
		}
		return nil, fmt.Errorf("store lock %s: %w", path, err)
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}
