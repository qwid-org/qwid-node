package syncServices

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// AUD5-3A-4 (design sections 2 and 3) on the sync path.

// The batch half of TestBatchAndKeptSuffixRefusedResetFatal (the kept
// suffix half is in services): a block of the batch whose application fails
// after changing the state, with the reset to its parent refused, stops the
// node and nothing of the batch is persisted; a failure before any state
// change does not stop it.
func TestBatchAndKeptSuffixRefusedResetFatal(t *testing.T) {
	for _, tc := range []struct {
		name  string
		err   error
		fatal bool
	}{
		{"after the state changed", fmt.Errorf("supply"), true},
		{"before any state change", fmt.Errorf("%w: sig", blocks.ErrNothingApplied), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
			withN01Node(t)
			withFreshMissingTx(t)
			withN01Clock(t)
			if statistics.GetStatsManager() == nil {
				statistics.InitStatsManager()
			}
			var fatal []string
			savedFatal := blocks.StateFatal
			blocks.StateFatal = func(m string) { fatal = append(fatal, m) }
			t.Cleanup(func() { blocks.StateFatal = savedFatal })

			holder := [common.AddressLength]byte{1, 2, 3}
			saved := applyBlockFunds
			applyBlockFunds = func(bl *blocks.Block, _ blocks.Block, _ *transactionsPool.MerkleTree, _ bool) error {
				defer account.TakeWriterForTest()()

				if bl.GetHeader().Height != 63 {
					return nil
				}
				if blocks.StateChanged(tc.err) {
					account.SetBalance(holder, 0) // the block's partial effect
				}
				t.Cleanup(blocks.FailStateCommitReadForTest(func(int64) error { return errors.New("injected SC read fault") }))
				return tc.err
			}
			t.Cleanup(func() { applyBlockFunds = saved })

			batch := h2Branch(t, k, chain[60], 5, 0) // 61..65
			recordHeaderRequest(requestedPeer, 60, 70)
			OnMessage(requestedPeer, shMessage(heightsFrom(60, 6), append([]blocks.Block{chain[60]}, batch...)))

			if tc.fatal {
				if len(fatal) != 1 || !strings.HasPrefix(fatal[0], "FATAL: the state could not be reset to height 62 ") ||
					!strings.Contains(fatal[0], "after a failed block: supply") || !strings.HasSuffix(fatal[0], blocks.StateFatalStep) {
					t.Fatalf("fatal stops: %q", fatal)
				}
			} else if len(fatal) != 0 {
				t.Fatalf("a refused reset with the state intact stopped the node: %q", fatal)
			}
			for h := int64(61); h <= 65; h++ {
				if batchSCStored(t, h) {
					t.Fatalf("height %d of the failed batch is a persist point", h)
				}
			}
		})
	}
}

// Review Focus 3: the node whose tip wins the equal-height order receives
// the losing block: it does not rewind and never holds its production; the
// node that receives the winning block rewinds, holds, and the hold ends
// when the adopted branch reaches the required height.
func TestEqualHeightWinnerNeverHolds(t *testing.T) {
	chain, batch, k := withSyncedBatch(t)
	ours := batch[4]
	// The rival differs from ours only in its second, so the equal-height
	// order decides on the first rule, the earlier second, whatever the
	// random keys make the tickets and hashes: an earlier second wins, a
	// later one loses (deterministic; a search over RANDAO seeds compared
	// hashes against ours and found no winner in ~1 run of 100). Each is
	// the first second of its side whose lottery the block wins.
	parent := batch[3]
	rival := func(wins bool) blocks.Block {
		step := int64(1)
		if wins {
			step = -1
		}
		// Stage 3E section 4: the difficulty is the block's whatever its
		// second, so any second after the parent's that wins will do; ours
		// is the first winner from its fixture second on (h2Stamp), the
		// winning rival lies between the parent's second and it.
		for d := int64(1); d < 120; d++ {
			r := ours
			s := ours.GetBlockTimeStamp() + step*d
			if s <= parent.GetBlockTimeStamp() {
				break
			}
			// The difficulty is the block's, whatever its second.
			r.BaseBlock.BlockTimeStamp = s
			r.BaseBlock.BaseHeader.SignatureMessage = blocks.NonceMessage(s, r.GetHeader().DelegatedAccount, parent, 65)
			if blocks.CheckLottery(r, parent) != nil {
				continue
			}
			sealH2Block(t, k, &r)
			if blocks.BetterAtEqualHeight(r, ours, parent) != wins {
				t.Fatalf("a rival %d s from ours: BetterAtEqualHeight = %v", step*d, !wins)
			}
			return r
		}
		t.Fatalf("no second within 120 s of ours wins the lottery (wins=%v)", wins)
		return blocks.Block{}
	}
	t.Cleanup(func() { services.RestoreKeptSuffixIfDue(time.Now()) })

	loser := rival(false)
	recordHeaderRequest(requestedPeer, 65, 75)
	OnMessage(requestedPeer, shMessage([]int64{65}, []blocks.Block{loser}))
	if h := common.GetHeight(); h != 65 {
		t.Fatalf("the winner moved to %d on a losing block", h)
	}
	if services.HasKeptSuffix() {
		t.Fatal("the winner rewound for a losing block")
	}
	if services.ProductionHeld(time.Now()) {
		t.Fatal("the winner of the equal-height order holds its production")
	}

	winner := rival(true)
	recordHeaderRequest(requestedPeer, 65, 75)
	OnMessage(requestedPeer, shMessage([]int64{65}, []blocks.Block{winner}))
	if h := common.GetHeight(); h >= 65 {
		t.Fatalf("the loser did not rewind (height %d)", h)
	}
	if !services.ProductionHeld(time.Now()) {
		t.Fatal("the loser of the equal-height order produces while it adopts the branch")
	}
	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, shMessage(heightsFrom(60, 6), []blocks.Block{chain[60], batch[0], batch[1], batch[2], batch[3], winner}))
	if h := common.GetHeight(); h != 65 {
		t.Fatalf("the branch with the winning tip: height %d, want 65", h)
	}
	if services.ProductionHeld(time.Now()) {
		t.Fatal("the hold outlived the required height")
	}
}
