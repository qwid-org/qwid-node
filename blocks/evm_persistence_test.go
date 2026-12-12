package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// TestEVMStatePersistsAcrossReload deploys nothing but exercises the
// persist/reopen path directly on blocks.State (stage 2D: a reopened store
// reads EM only and serves the persisted values).
func TestEVMStatePersistsAcrossReload(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	switchDB(t)

	var a common.Address
	a.ByteValue[0] = 0xCD
	StateMutex.Lock()
	State.SetCode(a, []byte{0x01, 0x02, 0x03})
	State.SetNonce(a, 42)
	State.SetState(a, common.Hash{0x0A}, common.Hash{0x0B})
	State.ResetTransient()
	StateMutex.Unlock()

	indexTestBlock(t, 100)
	if err := PersistState(100); err != nil {
		t.Fatal(err)
	}
	// Drop the in-memory state, then reopen the store over the database.
	InitStateDB()
	StateMutex.Lock()
	defer StateMutex.Unlock()
	if State.Height() != 100 {
		t.Fatalf("the reopened store is at %d, want 100", State.Height())
	}
	if n := State.GetNonce(a); n != 42 {
		t.Fatalf("nonce not persisted: %d", n)
	}
	if State.GetState(a, common.Hash{0x0A}) != (common.Hash{0x0B}) {
		t.Fatal("storage slot not persisted")
	}
}
