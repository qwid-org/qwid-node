package syncServices

import (
	"fmt"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Stage 2D ruling 1 / fix round 1 I1, the sync batch: a block of the batch
// whose application hits a local storage fault (blocks.ErrLocalStorage) -
// here after it changed a balance - is not applied: the node is back at the
// batch's persist point with the parent's state, the serving peer is neither
// charged nor banned, StateMutex is free; the same batch applies once the
// fault is gone. (That a failed store read during application IS
// ErrLocalStorage is blocks.TestStorageErrorFailsTheBlock /
// TestTokenLookupFaultIsLocal; the application is substituted here because
// the fixture blocks carry no state commitment.)
func TestTokenLookupFaultIsLocal(t *testing.T) {
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	withN01Node(t)
	withFreshMissingTx(t)
	withN01Clock(t)
	if statistics.GetStatsManager() == nil {
		statistics.InitStatsManager()
	}
	charged := 0
	savedPenalty := penalizeBatchSource
	penalizeBatchSource = func([4]byte) { charged++ }
	t.Cleanup(func() { penalizeBatchSource = savedPenalty })

	holder := [common.AddressLength]byte{1, 2, 3}
	parentBalance := account.GetBalance(holder)
	faults := 0
	saved := applyBlockFunds
	applyBlockFunds = func(bl *blocks.Block, _ blocks.Block, _ *transactionsPool.MerkleTree, _ bool) error {
		defer account.TakeWriterForTest()()

		if bl.GetHeader().Height == 63 && faults == 0 {
			faults++
			account.SetBalance(holder, 0) // the block's partial effect
			return fmt.Errorf("%w: injected token lookup fault", blocks.ErrLocalStorage)
		}
		return nil
	}
	t.Cleanup(func() { applyBlockFunds = saved })

	batch := h2Branch(t, k, chain[60], 5, 0) // 61..65
	msg := shMessage(heightsFrom(60, 6), append([]blocks.Block{chain[60]}, batch...))
	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, msg)

	if faults != 1 {
		t.Fatal("the fault was not injected")
	}
	if h := common.GetHeight(); h != 60 {
		t.Fatalf("after the local fault the node is at %d, want the batch's persist point 60", h)
	}
	if got := account.GetBalance(holder); got != parentBalance {
		t.Fatalf("the state is not the parent's: balance %d, want %d", got, parentBalance)
	}
	if charged != 0 || tcpip.IsIPBanned(requestedPeer) {
		t.Fatalf("the serving peer was charged %d time(s) / banned for a local fault", charged)
	}
	if !blocks.StateMutex.TryLock() {
		t.Fatal("StateMutex is held")
	}
	blocks.StateMutex.Unlock()
	if err := blocks.VerifyStateCommit(60); err != nil {
		t.Fatalf("the state after the reset: %v", err)
	}

	// The fault is gone: the same batch applies.
	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, msg)
	if h := common.GetHeight(); h != 65 {
		t.Fatalf("the same batch after the fault: height %d, want 65", h)
	}
	if err := blocks.VerifyStateCommit(65); err != nil {
		t.Fatalf("the batch end is not a persist point: %v", err)
	}
}
