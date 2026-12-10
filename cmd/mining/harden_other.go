//go:build !linux

package main

import "golang.org/x/sys/unix"

// hardenProcess: no core file (HOSTSUPPLY-16); PR_SET_DUMPABLE is Linux's.
func hardenProcess() error {
	return unix.Setrlimit(unix.RLIMIT_CORE, &unix.Rlimit{})
}
