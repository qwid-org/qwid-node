package syncServices

// Run 3, lane r3-consensus: R2-NETWORK-01 (sync path) at cb350b8, port of run
// 2's TestResearchR2SyncIneligibleBlockTogglesSyncing onto the stage 3F store
// (no account maps: resets are counted through the rewind hook).
//
// A solicited batch holding our tip and one block from a registered key that
// holds no stake, with the right state root: does it set IsSyncing, fail in
// application, reset the state, and go uncharged?

import (
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

var r3Resets []int64

func init() {
	services.RegisterRewindHook(func(h int64) { r3Resets = append(r3Resets, h) })
}

func TestResearchR3SyncIneligibleBlockTogglesSyncing(t *testing.T) {
	var stranger *h2Key
	chain, _ := withH2Chain(t, func() *h2Key {
		stranger = newH2Key(t)
		return newH2Key(t)
	})
	savedSync := common.IsSyncing.Load()
	common.IsSyncing.Store(false)
	t.Cleanup(func() { common.IsSyncing.Store(savedSync) })
	if tcpip.IsIPBanned(requestedPeer) {
		t.Fatal("setup: peer already banned")
	}
	t.Setenv("HOME", t.TempDir())

	root, err := blocks.ComputeStateRoot()
	if err != nil {
		t.Fatal(err)
	}
	bl := h2Block(t, stranger, chain[60], 0)
	bl.BaseBlock.BaseHeader.StateRoot = root
	sealH2Block(t, stranger, &bl)

	syncingDuringApply, applyErr := false, error(nil)
	saved := applyBlockFunds
	applyBlockFunds = func(b *blocks.Block, p blocks.Block, mt *transactionsPool.MerkleTree, c bool) error {
		syncingDuringApply = common.IsSyncing.Load()
		applyErr = saved(b, p, mt, c)
		return applyErr
	}
	t.Cleanup(func() { applyBlockFunds = saved })

	r3Resets = nil
	recordHeaderRequest(requestedPeer, 59, 70)
	start := time.Now()
	OnMessage(requestedPeer, shMessage(heightsFrom(60, 2), []blocks.Block{chain[60], bl}))
	took := time.Since(start)

	t.Logf("RESULT R2-NETWORK-01 sync: IsSyncing during apply %v, apply error %q, resets %v, handler %s, peer banned %v, height %d",
		syncingDuringApply, applyErr, r3Resets, took.Truncate(time.Microsecond), tcpip.IsIPBanned(requestedPeer), common.GetHeight())
	assertChainIntact(t, 60)
	if applyErr != nil && !tcpip.IsIPBanned(requestedPeer) {
		t.Errorf("R2-NETWORK-01 (sync path): a block from a key with no stake reached block application (IsSyncing=%v), "+
			"was reset %d time(s), and the peer was not charged", syncingDuringApply, len(r3Resets))
	}
}
