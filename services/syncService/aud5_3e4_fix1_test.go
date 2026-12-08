package syncServices

import (
	"fmt"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

// AUD5-3E-4 fix round 1. The fork gate and the batch verify pass run without
// common.BlockMutex, one handler per connection: another handler's fork
// rewind or kept-suffix restore may change our stored chain between the
// load of the parent and the read of the difficulty anchor. That is our
// state moving, never the peer's fault: nobody is charged, nothing applied,
// and an honest block is accepted once the chain is back.

// swapOnRead runs swap once, at the first anchor read of the source it wraps.
type swapOnRead struct {
	src   blocks.TimeSource
	fired *bool
	swap  func()
}

func (s swapOnRead) TimestampAt(h int64) (int64, error) {
	if !*s.fired {
		*s.fired = true
		s.swap()
	}
	return s.src.TimestampAt(h)
}

// withSwapAtAnchorRead makes the stored source of the unlocked checks
// (checkTimes) for parent run swap at its first read. It reports whether it
// fired.
func withSwapAtAnchorRead(t *testing.T, parent blocks.Block, swap func()) *bool {
	t.Helper()
	fired := false
	saved := checkTimes
	checkTimes = func(p blocks.Block) blocks.TimeSource {
		src := saved(p)
		if p.BlockHash == parent.BlockHash {
			return swapOnRead{src: src, fired: &fired, swap: swap}
		}
		return src
	}
	t.Cleanup(func() { checkTimes = saved })
	return &fired
}

// replaceStored puts at height h a block like ours but stamped 200 s earlier
// - another branch's block - as a rewind followed by another branch's store
// would; dropOld also deletes our block's record by hash, as the rewind does.
// It returns the restore.
func replaceStored(t *testing.T, ours blocks.Block, dropOld bool) func() {
	t.Helper()
	other := ours
	other.BaseBlock.BlockTimeStamp -= 200
	var err error
	if other.BlockHash, err = other.CalcBlockHash(); err != nil {
		t.Fatal(err)
	}
	if dropOld {
		if err := database.MainDB.Delete(append(common.BlocksDBPrefix[:], ours.BlockHash.GetBytes()...)); err != nil {
			t.Fatal(err)
		}
	}
	if err := other.StoreBlock(); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := database.MainDB.Delete(append(common.BlocksDBPrefix[:], other.BlockHash.GetBytes()...)); err != nil {
			t.Fatal(err)
		}
		if err := ours.StoreBlock(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestForkGateChainMovedChargesNobody(t *testing.T) {
	for _, tc := range []struct {
		name string
		// at is the height whose stored block moves; dropOld: our block's
		// record by hash is gone too.
		at      int64
		dropOld bool
	}{
		// The parent itself is no longer ours: the stored source refuses.
		{"parent replaced", 58, true},
		// Below the parent (59's anchor 54), the parent still ours: a source
		// reading by height would answer the other branch's second.
		{"anchor replaced", 54, true},
		// Our block's record by hash still there: the parent's own ancestry
		// is read, the gate judges the block as it is and adopts it at once.
		{"anchor replaced, our record kept", 54, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
			charges := countSyncCharges(t)
			branch := h2Branch(t, k, chain[58], 3, 0) // 59..61: stronger than ours
			var restore func()
			fired := withSwapAtAnchorRead(t, chain[58], func() { restore = replaceStored(t, chain[tc.at], tc.dropOld) })

			recordHeaderRequest(requestedPeer, 50, 70)
			OnMessage(requestedPeer, shMessage(heightsFrom(59, 3), branch))
			if !*fired {
				t.Fatal("setup: the gate read no anchor")
			}
			if *charges != 0 {
				t.Fatalf("%d charge(s) for our own chain moving under the gate", *charges)
			}
			if tc.dropOld {
				assertChainIntact(t, 60)
				if got, err := blocks.LoadHashOfBlock(57); err != nil || string(got) != string(chain[57].BlockHash.GetBytes()) {
					t.Fatalf("block 57 changed: %v", err)
				}
			}
			restore()
			if tc.dropOld {
				// The chain back as it was, the same branch is adopted.
				recordHeaderRequest(requestedPeer, 50, 70)
				OnMessage(requestedPeer, shMessage(heightsFrom(59, 3), branch))
			}
			assertAdoptedAt(t, 58)
			if *charges != 0 {
				t.Fatalf("%d charge(s)", *charges)
			}
		})
	}
}

func TestBatchVerifyChainMovedChargesNobody(t *testing.T) {
	for _, tc := range []struct {
		name string
		at   int64 // 61's anchor is 56
	}{
		{"parent replaced", 60},
		{"anchor replaced", 56},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
			withN01Node(t)
			withFreshMissingTx(t)
			withN01Clock(t)
			withAppliedFunds(t)
			charges := countSyncCharges(t)
			batch := h2Branch(t, k, chain[60], 5, 0) // 61..65
			var restore func()
			fired := withSwapAtAnchorRead(t, chain[60], func() { restore = replaceStored(t, chain[tc.at], true) })

			recordHeaderRequest(requestedPeer, 60, 70)
			OnMessage(requestedPeer, shMessage(heightsFrom(60, 6), append([]blocks.Block{chain[60]}, batch...)))
			if !*fired {
				t.Fatal("setup: the batch read no anchor")
			}
			if *charges != 0 {
				t.Fatalf("%d charge(s) for our own chain moving under the batch", *charges)
			}
			if h := common.GetHeight(); h != 60 {
				t.Fatalf("the batch applied up to %d on a moved chain, want nothing applied (60)", h)
			}
			restore()
			recordHeaderRequest(requestedPeer, 60, 70)
			OnMessage(requestedPeer, shMessage(heightsFrom(60, 6), append([]blocks.Block{chain[60]}, batch...)))
			if h := common.GetHeight(); h != 65 {
				t.Fatalf("the honest batch on the restored chain reached %d, want 65", h)
			}
			if *charges != 0 {
				t.Fatalf("%d charge(s)", *charges)
			}
		})
	}
}

// Minor 1: a deferred header's difficulty is still bounded - by the global
// bounds and by one controller step from the previous header (a rise of at
// most DifficultyGain*(T-1) = 36, since a span is at least w seconds; a fall
// of at most 120).
func TestDeferredDifficultyIsBounded(t *testing.T) {
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	parent := chain[57]
	pd := parent.GetHeader().Difficulty
	blind := unreadableTimes{fmt.Errorf("%w: test", blocks.ErrAnchorUnavailable)}
	for _, tc := range []struct {
		d    int32
		want linkState
	}{
		{10, notLinked},            // below MinDifficulty
		{pd + 36, linkedDeferred},  // the largest rise
		{pd + 37, notLinked},       // more than any span allows
		{pd - 120, linkedDeferred}, // the largest fall
		{pd - 121, notLinked},      // more than one step
		{pd, linkedDeferred},       // unchanged
	} {
		bl := h2Block(t, k, parent, 0)
		bl.BaseBlock.BaseHeader.Difficulty = tc.d
		redrawH2(t, k, &bl, parent)
		if got := linkedHeader(bl, 58, parent, stakeSnapshots{}, blind); got != tc.want {
			t.Errorf("a deferred header at d = %d (parent %d): %d, want %d", tc.d, pd, got, tc.want)
		}
	}
}

// redrawH2 restamps bl at the first second from its own on which it wins at
// its declared difficulty, and reseals it.
func redrawH2(t *testing.T, k *h2Key, bl *blocks.Block, parent blocks.Block) {
	t.Helper()
	h := bl.GetHeader().Height
	ts, won := blocks.WinningSecond(parent, bl.GetHeader().DelegatedAccount, h, bl.GetBlockTimeStamp(), bl.GetBlockTimeStamp()+1_000_000, 0, bl.GetHeader().Difficulty)
	if !won {
		t.Fatalf("no winning second at d = %d", bl.GetHeader().Difficulty)
	}
	bl.BaseBlock.BlockTimeStamp = ts
	bl.BaseBlock.BaseHeader.SignatureMessage = blocks.NonceMessage(ts, bl.GetHeader().DelegatedAccount, parent, h)
	sealH2Block(t, k, bl)
}
