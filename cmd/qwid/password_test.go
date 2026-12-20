package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPasswordFileMustBeOwnerOnly(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "pass")
	if err := os.WriteFile(p, []byte("secret words\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readPasswordFile(p); err == nil {
		t.Fatal("a password file others may read was accepted")
	}
	if err := os.Chmod(p, 0o600); err != nil {
		t.Fatal(err)
	}
	b, err := readPasswordFile(p)
	if err != nil || string(b) != "secret words" {
		t.Fatalf("owner-only file: %q, %v (want the line without its newline)", b, err)
	}
	if _, err := readPasswordFile(dir); err == nil {
		t.Fatal("a directory was accepted as a password file")
	}
}
