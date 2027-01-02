package handlers

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/testhome"
)

// TestMain binds the package's tests to one network (stage 2A): every
// signature signs SigningMessage(kind, hash) under the ChainTag, which a node
// sets from genesis. A test that needs another tag, or none, uses
// common.SetChainTagForTest / ClearChainTagForTest, which restore this one.
func TestMain(m *testing.M) {
	if err := common.SetChainTag([32]byte{0x7E, 0x57, 0x7A, 0x67}); err != nil {
		fmt.Fprintln(os.Stderr, "cannot set the test chain tag:", err)
		os.Exit(1)
	}
	// The wait of a refused login has its own test (login_timing_test.go).
	waitFailedLogin = func(context.Context, time.Duration) {}
	// Wallets are created under HOME: never the real one.
	os.Exit(testhome.Run(m))
}
