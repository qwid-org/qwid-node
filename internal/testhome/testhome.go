// Package testhome runs a package's tests with HOME pointed at a throw-away
// directory. Wallets live under os.UserHomeDir()/.qwid (wallet.EmptyWallet,
// StoreJSON, LoadJSON): a test that creates or stores one with the real HOME
// can overwrite an operator's wallet. Every package whose tests create
// wallets runs them through Run; no test may read or write ~/.qwid.
package testhome

import (
	"fmt"
	"os"
)

// Runner is *testing.M.
type Runner interface{ Run() int }

// Run sets HOME to a new temporary directory, runs m and removes the
// directory. It returns m's exit code (1 when the directory cannot be made).
func Run(m Runner) int {
	home, err := os.MkdirTemp("", "qwid-test-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot create a temporary HOME:", err)
		return 1
	}
	defer os.RemoveAll(home)
	if err := os.Setenv("HOME", home); err != nil {
		fmt.Fprintln(os.Stderr, "cannot set HOME:", err)
		return 1
	}
	return m.Run()
}
