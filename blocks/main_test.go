package blocks

import (
	"fmt"
	"os"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/testhome"
)

// TestMain binds the package's tests to one network (stage 2A): every
// signature signs SigningMessage(kind, hash) under the ChainTag, which a node
// sets from genesis. A test that needs another tag, or none, uses
// common.SetChainTagForTest / ClearChainTagForTest, which restore this one.
func TestMain(m *testing.M) {
	if err := common.SetChainTag([32]byte{0x7E, 0x57, 'b', 'l', 'o', 'c', 'k', 's'}); err != nil {
		fmt.Fprintln(os.Stderr, "cannot set the test chain tag:", err)
		os.Exit(1)
	}
	// Wallets are created under HOME: never the real one.
	// The EVM state of tests that open no database lives in memory; a
	// node binds it to its database or stops (stage 2D).
	account.EnableAssertsForTest()
	UseMemStateBackendForTest()
	os.Exit(testhome.Run(m))
}
