package syncServices

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/statistics"
)

func batchSCStored(t *testing.T, h int64) bool {
	t.Helper()
	_, found, err := database.MainDB.GetOptional(append(common.StateCommitDBPrefix[:], common.GetByteInt64(h)...))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// withSyncedBatch is the H2 chain at 60 with the batch 61..65 applied by the
// sync handler: the sync cadence, one persist point at the batch end.
func withSyncedBatch(t *testing.T) ([]blocks.Block, []blocks.Block, *h2Key) {
	t.Helper()
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	withN01Node(t)
	withFreshMissingTx(t)
	withN01Clock(t)
	withAppliedFunds(t)
	if statistics.GetStatsManager() == nil {
		statistics.InitStatsManager()
	}
	batch := h2Branch(t, k, chain[60], 5, 0) // 61..65
	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, shMessage(heightsFrom(60, 6), append([]blocks.Block{chain[60]}, batch...)))
	if h := common.GetHeight(); h != 65 {
		t.Fatalf("the batch: height %d, want 65", h)
	}
	for h := int64(61); h <= 64; h++ {
		if batchSCStored(t, h) {
			t.Fatalf("height %d inside the batch is a persist point: not the sync cadence", h)
		}
	}
	if !batchSCStored(t, 65) {
		t.Fatal("the batch end is not a persist point")
	}
	return chain, batch, k
}

// Fix round 1, M-batch: rewinds at the sync cadence, where only the batch
// end is a persist point.
func TestRewindTargetInsideASyncBatch(t *testing.T) {
	// (a) A rewind into the batch lands on the previous persist point, the
	// batch start: its state commits, the blocks above are gone.
	t.Run("into the batch", func(t *testing.T) {
		withSyncedBatch(t)
		services.ResetAccountsAndBlocksSync(63)
		if h := common.GetHeight(); h != 60 {
			t.Fatalf("a rewind to 63 landed on %d, want the batch start 60", h)
		}
		if err := blocks.VerifyStateCommit(60); err != nil {
			t.Fatalf("the state after the rewind is not 60's: %v", err)
		}
		for h := int64(61); h <= 65; h++ {
			if _, err := blocks.LoadBlock(h); err == nil {
				t.Fatalf("block %d is still stored", h)
			}
			if batchSCStored(t, h) {
				t.Fatalf("the persist point %d survived the rewind", h)
			}
		}
	})

	// (b) A better block at the batch tip: the one-block rewind lands on
	// the batch start (64 is no persist point), and the node then takes the
	// competing block after re-applying 61..64.
	t.Run("one-block rewind at the batch tip", func(t *testing.T) {
		chain, batch, k := withSyncedBatch(t)
		ours := batch[4]
		var rival blocks.Block
		for s := byte(1); ; s++ {
			rival = ours
			seed := bytes.Repeat([]byte{s}, 32)
			rival.BaseBlock.RandCommit, rival.BaseBlock.RandMix, rival.BaseBlock.RandOracle = blocks.RandaoFields(batch[3], 65, nil, seed)
			sealH2Block(t, k, &rival)
			if blocks.BetterAtEqualHeight(rival, ours, batch[3]) {
				break
			}
			if s == 200 {
				t.Fatal("no competing block wins the equal-height order")
			}
		}
		recordHeaderRequest(requestedPeer, 65, 75)
		OnMessage(requestedPeer, shMessage([]int64{65}, []blocks.Block{rival}))
		if h := common.GetHeight(); h != 60 {
			t.Fatalf("after the equal-height rewind the node is at %d, want the batch start 60", h)
		}
		if err := blocks.VerifyStateCommit(60); err != nil {
			t.Fatalf("the state after the rewind: %v", err)
		}
		if !services.HasKeptSuffix() {
			t.Fatal("the removed blocks were not kept")
		}

		recordHeaderRequest(requestedPeer, 60, 70)
		OnMessage(requestedPeer, shMessage(heightsFrom(60, 6), []blocks.Block{chain[60], batch[0], batch[1], batch[2], batch[3], rival}))
		if h := common.GetHeight(); h != 65 {
			t.Fatalf("the branch with the competing tip: height %d, want 65", h)
		}
		got, err := blocks.LoadBlock(65)
		if err != nil || !bytes.Equal(got.BlockHash.GetBytes(), rival.BlockHash.GetBytes()) {
			t.Fatalf("block 65 is not the competing one (%v)", err)
		}
		if err := blocks.VerifyStateCommit(65); err != nil {
			t.Fatalf("the new tip is not a persist point: %v", err)
		}
	})
}
