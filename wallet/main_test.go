package wallet

import (
	"fmt"
	"os"
	"testing"
)

// TestMain runs the whole package with HOME pointed at a throw-away directory.
// Several tests store and reload wallets by number (StoreJSON / LoadJSON write
// under os.UserHomeDir()/.qwid/wallet/<n>), and with the real HOME a plain
// `go test ./...` overwrote the operator's ~/.qwid/wallet/255 - the website's
// faucet wallet - with a test wallet of a known password. No test in this
// package may touch the real ~/.qwid.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "qwid-wallet-test-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot create a temporary HOME:", err)
		os.Exit(1)
	}
	if err := os.Setenv("HOME", home); err != nil {
		fmt.Fprintln(os.Stderr, "cannot set HOME:", err)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
