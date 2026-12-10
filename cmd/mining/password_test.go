package main

import (
	"os"
	"path/filepath"
	"testing"
)

// HOSTSUPPLY-15: an unattended start reads wallet 0's password from an
// owner-only regular file, one trailing newline stripped.
func TestReadPasswordFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "wallet-password")
	if err := os.WriteFile(path, []byte("s3cret pass\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := passwordFileArg([]string{"-pprof", "-password-file=" + path, "203.0.113.5"}); got != path {
		t.Fatalf("passwordFileArg = %q", got)
	}
	if peers, err := parsePeerIPs([]string{"-password-file=" + path, "203.0.113.5"}); err != nil || len(peers) != 1 {
		t.Fatalf("the flag is read as a peer: %v %v", peers, err)
	}
	pw, err := readPasswordFile(path)
	if err != nil || string(pw) != "s3cret pass" {
		t.Fatalf("owner-only file: %q, %v", pw, err)
	}
	for _, mode := range []os.FileMode{0o640, 0o604, 0o660} {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		if _, err := readPasswordFile(path); err == nil {
			t.Errorf("a password file with mode %v is accepted", mode)
		}
	}
	if _, err := readPasswordFile(dir); err == nil {
		t.Error("a directory is accepted as the password file")
	}
}
