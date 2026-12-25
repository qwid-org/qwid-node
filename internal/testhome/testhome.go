// Package testhome runs a package's tests with HOME pointed at a throw-away
// directory. Wallets live under os.UserHomeDir()/.qwid (wallet.EmptyWallet,
// StoreJSON, LoadJSON): a test that creates or stores one with the real HOME
// can overwrite an operator's wallet. Every package whose tests create
// wallets runs them through Run; no test may read or write ~/.qwid.
package testhome

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

// Runner is *testing.M.
type Runner interface{ Run() int }

// EnvContent is the .qwid/.env Run writes into the temporary HOME: exactly
// the values package common reads at init (common/const.go). A fuzz worker
// is a child process that inherits HOME and runs package init again; with
// an empty HOME its init stopped ("Error loading .env file") and fuzzing
// never started (ruling R23).
const EnvContent = "DELEGATED_ACCOUNT=1\nREWARD_PERCENTAGE=200\nNODE_IP=127.0.0.1\nHEIGHT_OF_NETWORK=0\n"

// Run sets HOME to a new temporary directory holding .qwid/.env
// (EnvContent), runs m, removes the directory and restores HOME. It returns
// m's exit code (1 when the directory cannot be made).
func Run(m Runner) int {
	home, err := os.MkdirTemp("", "qwid-test-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot create a temporary HOME:", err)
		return 1
	}
	defer os.RemoveAll(home)
	if err := os.MkdirAll(filepath.Join(home, ".qwid"), 0o700); err != nil {
		fmt.Fprintln(os.Stderr, "cannot create the temporary .qwid:", err)
		return 1
	}
	if err := os.WriteFile(filepath.Join(home, ".qwid", ".env"), []byte(EnvContent), 0o600); err != nil {
		fmt.Fprintln(os.Stderr, "cannot write the temporary .env:", err)
		return 1
	}
	for _, name := range homeNames() {
		before, had := os.LookupEnv(name)
		if err := os.Setenv(name, home); err != nil {
			fmt.Fprintf(os.Stderr, "cannot set %s: %v\n", name, err)
			return 1
		}
		defer func() {
			if had {
				os.Setenv(name, before)
			} else {
				os.Unsetenv(name)
			}
		}()
	}
	return m.Run()
}

// homeNames is what os.UserHomeDir reads, and HOME.
func homeNames() []string {
	if runtime.GOOS == "windows" {
		return []string{"HOME", "USERPROFILE"}
	}
	return []string{"HOME"}
}
