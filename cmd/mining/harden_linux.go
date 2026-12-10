//go:build linux

package main

import "golang.org/x/sys/unix"

// hardenProcess keeps wallet 0's password and keys out of core dumps
// (HOSTSUPPLY-16): no core file, and not dumpable - which also refuses a
// ptrace attach by other processes of the same user. The systemd unit
// (docs/systemd/qwid-node.service) keeps the node out of swap.
func hardenProcess() error {
	if err := unix.Setrlimit(unix.RLIMIT_CORE, &unix.Rlimit{}); err != nil {
		return err
	}
	return unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0)
}
