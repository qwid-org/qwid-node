package syncServices

import (
	"fmt"
	"os"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/testhome"
	"github.com/qwid-org/qwid-node/services/transactionServices"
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
	// Sync messages in tests come from peers with no connection: count them
	// as connected sync peers, so their fallback headers get a slot.
	transactionServices.SetSyncPeerConnectedForTest(func([4]byte) bool { return true })
	// Wallets are created under HOME: never the real one.
	// The EVM state of tests that open no database lives in memory; a
	// node binds it to its database or stops (stage 2D).
	blocks.UseMemStateBackendForTest()
	os.Exit(testhome.Run(m))
}
