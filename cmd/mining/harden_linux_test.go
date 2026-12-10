//go:build linux

package main

import (
	"testing"

	"golang.org/x/sys/unix"
)

// HOSTSUPPLY-16: after hardenProcess the node writes no core file and is not
// dumpable.
func TestHardenProcess(t *testing.T) {
	if err := hardenProcess(); err != nil {
		t.Fatal(err)
	}
	var r unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_CORE, &r); err != nil {
		t.Fatal(err)
	}
	if r.Cur != 0 || r.Max != 0 {
		t.Fatalf("core limit %d/%d, want 0/0", r.Cur, r.Max)
	}
	if d, err := unix.PrctlRetInt(unix.PR_GET_DUMPABLE, 0, 0, 0, 0); err != nil || d != 0 {
		t.Fatalf("PR_GET_DUMPABLE = %d, %v; want 0", d, err)
	}
}
