package wallet

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// TestMain runs the whole package with HOME pointed at a throw-away directory.
// Several tests store and reload wallets by number (StoreJSON / LoadJSON write
// under os.UserHomeDir()/.qwid/wallet/<n>), and with the real HOME a plain
// `go test ./...` overwrote the operator's ~/.qwid/wallet/255 - the website's
// faucet wallet - with a test wallet of a known password. No test in this
// package may touch the real ~/.qwid: every file the package writes is
// checked to lie under the temporary directory (writeGuard), and a write
// outside it fails the run.
//
// It also binds the package's tests to one network (stage 2A): recovery
// secrets and RANDAO seeds derive under the ChainTag. A test that needs
// another tag, or none, uses common.SetChainTagForTest / ClearChainTagForTest.
func TestMain(m *testing.M) {
	if err := common.SetChainTag([32]byte{0x7E, 0x57, 'w', 'a', 'l', 'l', 'e', 't'}); err != nil {
		fmt.Fprintln(os.Stderr, "cannot set the test chain tag:", err)
		os.Exit(1)
	}
	home, err := os.MkdirTemp("", "qwid-wallet-test-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot create a temporary HOME:", err)
		os.Exit(1)
	}
	if err := os.Setenv("HOME", home); err != nil {
		fmt.Fprintln(os.Stderr, "cannot set HOME:", err)
		os.Exit(1)
	}
	walletWriteHook = writeGuard
	code := m.Run()
	os.RemoveAll(home)
	if v := guardViolations(); len(v) > 0 {
		fmt.Fprintln(os.Stderr, "wallet tests wrote outside the temporary directory:", v)
		code = 1
	}
	os.Exit(code)
}

var (
	guardMu      sync.Mutex
	guardOutside []string
)

// writeGuard refuses, and records, a write outside the temporary directory
// (where the temporary HOME and every t.TempDir live).
func writeGuard(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	tmp := filepath.Clean(os.TempDir()) + string(filepath.Separator)
	if strings.HasPrefix(abs, tmp) {
		return nil
	}
	guardMu.Lock()
	guardOutside = append(guardOutside, abs)
	guardMu.Unlock()
	return fmt.Errorf("test write outside the temporary directory: %s", abs)
}

func guardViolations() []string {
	guardMu.Lock()
	defer guardMu.Unlock()
	return append([]string(nil), guardOutside...)
}

// setWriteHookForTest adds f to the write guard until the returned restore
// runs.
func setWriteHookForTest(f func(path string) error) (restore func()) {
	prev := walletWriteHook
	walletWriteHook = func(path string) error {
		if prev != nil {
			if err := prev(path); err != nil {
				return err
			}
		}
		return f(path)
	}
	return func() { walletWriteHook = prev }
}

// The guard itself: a write under the real HOME of the machine (outside the
// temporary directory) is refused and recorded.
func TestWriteGuardRefusesWritesOutsideTemporaryHome(t *testing.T) {
	if err := writeGuard(filepath.Join(t.TempDir(), "wallet0.json")); err != nil {
		t.Fatalf("a write under the temporary directory was refused: %v", err)
	}
	outside := "/nonexistent-qwid-guard-check/.qwid/wallet/0/wallet0.json"
	before := len(guardViolations())
	if err := atomicWriteFile(outside, []byte("{}"), 0600); err == nil {
		t.Fatal("a write outside the temporary directory went through")
	}
	// Not a violation of THIS run: drop the record the check made.
	guardMu.Lock()
	guardOutside = guardOutside[:before]
	guardMu.Unlock()
	if home, _ := os.UserHomeDir(); !strings.HasPrefix(home, filepath.Clean(os.TempDir())) {
		t.Fatalf("HOME %s is not the temporary one", home)
	}
}
