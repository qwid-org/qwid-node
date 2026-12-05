package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestStoreLockIsExclusive(t *testing.T) {
	store := filepath.Join(t.TempDir(), "store.json")
	release, err := lockStore(store)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lockStore(store); err == nil || !strings.Contains(err.Error(), "another saleBot") {
		t.Fatalf("second lock while the first is held: %v", err)
	}
	release()
	release2, err := lockStore(store)
	if err != nil {
		t.Fatalf("lock after release: %v", err)
	}
	release2()
}
