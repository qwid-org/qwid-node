package syncServices

import (
	"fmt"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/message"
	"github.com/qwid-org/qwid-node/services"
)

// AUD5-3E-4, stage 3E section 4.2 (ruling R4): a batch of a deeper fork
// starts above a fork point we do not know yet, so the difficulty of its
// lowest headers (their anchors lie below the batch) cannot be judged on
// arrival. Only those may be deferred, only in the evidence that makes the
// node ask for the fork point, and the node never rewinds on a header whose
// difficulty was not judged: at the join every deferred header is judged on
// the chain the answer completes, and one that fails, or is still
// undecidable, cuts the branch below itself.

// forkRequestRange reads the gh request the node queued (withSyncSendChannel).
func forkRequestRange(t *testing.T, out chan []byte) (from, to int64) {
	t.Helper()
	select {
	case sent := <-out:
		ok, amsg := message.CheckValidMessage(sent[4:])
		if !ok || string(amsg.GetHead()) != "gh" {
			t.Fatalf("expected a gh request, got %q", sent)
		}
		from = common.GetInt64FromByte(amsg.GetTransactionsBytes()[[2]byte{'B', 'H'}][0])
		to = common.GetInt64FromByte(amsg.GetTransactionsBytes()[[2]byte{'E', 'H'}][0])
		return from, to
	default:
		t.Fatal("no fork header request was sent")
	}
	return 0, 0
}

// TestMinorityNodeAdoptsHonestFork3Deep: an honest branch forking three
// below our tip (on our block 57), longer than ours. Its batch starts at 59,
// so the anchors of 59..63 (54..58) lie below it: without the deferral its
// evidence would end at 59, below our height, and the node would never ask
// for the fork point. With it the node asks, the answer completes the chain
// below the deferred headers, the join judges each of them and the branch is
// adopted at 57. Wired through OnMessage: the batch, the fork request, its
// answer, the fork gate and RewindForFork.
func TestMinorityNodeAdoptsHonestFork3Deep(t *testing.T) {
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	charges := countSyncCharges(t)
	branch := h2Branch(t, k, chain[57], 6, 0) // 58..63
	out := withSyncSendChannel(t)
	recordHeaderRequest(requestedPeer, 50, 70)

	// The batch alone judges the difficulty of none of 60..63 (59 is the
	// run's first header, the fork block the gate judges): deferred.
	if tip, deferred := branchTipFrom(branch[1:], heightsFrom(59, 5), 0, nil, nil); tip != 63 || len(deferred) != 4 {
		t.Fatalf("the deeper batch reached %d with %d deferred header(s), want 63 with 4", tip, len(deferred))
	}
	OnMessage(requestedPeer, shMessage(heightsFrom(59, 5), branch[1:]))
	assertChainIntact(t, 60)
	from, to := forkRequestRange(t, out)
	if from > 58 || to < 59 {
		t.Fatalf("fork request %d..%d does not cover the fork block 58 and the batch's first block", from, to)
	}

	answer := append([]blocks.Block{}, chain[from:58]...)
	answer = append(answer, branch[:to-57]...)
	OnMessage(requestedPeer, shMessage(heightsFrom(from, len(answer)), answer))

	assertAdoptedAt(t, 57)
	if *charges != 0 {
		t.Fatalf("%d charge(s) for an honest branch", *charges)
	}
}

// TestDeferredDifficultyNeverRewinds: the same walk, but the branch's 61
// declares a difficulty the controller does not give (one more), with a
// lottery won at it and 62, 63 built consistently on it. 61's anchor (56)
// lies below the batch: deferred, so the node asks for the fork point. At
// the join 61 is judged on the completed chain and fails: the branch counts
// up to 60, not above our tip 60 at an earlier second, so the node does not
// rewind - and nobody is charged (the competing block itself is valid).
func TestDeferredDifficultyNeverRewinds(t *testing.T) {
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	charges := countSyncCharges(t)
	honest := h2Branch(t, k, chain[57], 3, 0) // 58..60
	skewed := h2Branch(t, k, honest[2], 3, 1) // 61 (d+1), 62, 63
	branch := append(append([]blocks.Block{}, honest...), skewed...)
	if want, err := blocks.NextDifficulty(honest[2], h2Times(honest[2])); err != nil || skewed[0].GetHeader().Difficulty != want+1 {
		t.Fatalf("setup: 61 declares %d, want the controller's %d + 1 (%v)", skewed[0].GetHeader().Difficulty, want, err)
	}
	out := withSyncSendChannel(t)
	recordHeaderRequest(requestedPeer, 50, 70)

	OnMessage(requestedPeer, shMessage(heightsFrom(59, 5), branch[1:]))
	assertChainIntact(t, 60)
	from, to := forkRequestRange(t, out)
	if from > 58 || to < 59 {
		t.Fatalf("fork request %d..%d does not cover the fork block 58", from, to)
	}
	answer := append([]blocks.Block{}, chain[from:58]...)
	answer = append(answer, branch[:to-57]...)
	OnMessage(requestedPeer, shMessage(heightsFrom(from, len(answer)), answer))

	assertChainIntact(t, 60)
	if services.HasKeptSuffix() {
		t.Fatal("a fork rewind kept a suffix: the node rewound on a header whose difficulty failed")
	}
	for h := int64(58); h <= 60; h++ {
		if got, err := blocks.LoadBlock(h); err != nil || got.BlockHash != chain[h].BlockHash {
			t.Fatalf("our block %d was replaced or lost (%v)", h, err)
		}
	}
	if *charges != 0 {
		t.Fatalf("%d charge(s): the deferred refusal is not the competing block's failure", *charges)
	}

	// The join directly: the carried evidence of the batch, joined with the
	// answer on our block 57, stops at 60.
	carried := evidenceFrom(branch[1:], heightsFrom(59, 5), 0, nil)
	if carried.tip != 63 || len(carried.deferred) != 4 {
		t.Fatalf("setup: the carried evidence reaches %d with %d deferred", carried.tip, len(carried.deferred))
	}
	join := append([]blocks.Block{chain[57]}, branch[:3]...) // 57..60
	if tip, _ := branchTipFrom(join, heightsFrom(57, 4), 1, carried, storedTimesBelow(57)); tip != 60 {
		t.Fatalf("the join with a failing deferred 61 reaches %d, want 60", tip)
	}

	// A carried deferred header that stays undecidable at the join counts
	// as failed. An honest branch on 57: its carried anchor 59 and its
	// deferred 60 are judged there (anchors 54 and 55), but our chain is
	// made to answer nothing from 56 up, so 61 (anchor 56) cannot be judged
	// - the branch counts up to 60, not to 63.
	good := h2Branch(t, k, chain[57], 6, 0) // 58..63
	goodCarried := evidenceFrom(good[1:], heightsFrom(59, 5), 0, nil)
	goodJoin := append([]blocks.Block{chain[57]}, good[:3]...) // 57..60
	if tip, _ := branchTipFrom(goodJoin, heightsFrom(57, 4), 1, goodCarried, storedTimesBelow(57)); tip != 63 {
		t.Fatalf("setup: the honest join reaches %d, want 63", tip)
	}
	partial := upToTimes{src: storedTimesBelow(57), top: 55}
	if tip, _ := branchTipFrom(goodJoin, heightsFrom(57, 4), 1, goodCarried, partial); tip != 60 {
		t.Fatalf("the join with deferred 61 undecidable reaches %d, want 60: undecidable must count as failed", tip)
	}
}

// upToTimes answers the heights up to top from src and refuses the others
// as not available.
type upToTimes struct {
	src blocks.TimeSource
	top int64
}

func (u upToTimes) TimestampAt(h int64) (int64, error) {
	if h > u.top {
		return 0, fmt.Errorf("%w: test, height %d", blocks.ErrAnchorUnavailable, h)
	}
	return u.src.TimestampAt(h)
}

// TestVerifiedAheadNeverDefers: verifiedAheadTop judges headers on our own
// tip, so every anchor is ours or the run's; an anchor it cannot read
// (linkedDeferred) stops the run there - it never arms the verified-ahead
// record on an unjudged difficulty.
func TestVerifiedAheadNeverDefers(t *testing.T) {
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	ahead := h2Branch(t, k, chain[60], 3, 0) // 61..63
	if top, _ := verifiedAheadTop(ahead, heightsFrom(61, 3), 60); top != 63 {
		t.Fatalf("setup: verifiedAheadTop over an honest run = %d, want 63", top)
	}
	saved := anchorTimes
	anchorTimes = func(blocks.Block) blocks.TimeSource {
		return unreadableTimes{fmt.Errorf("%w: test", blocks.ErrAnchorUnavailable)}
	}
	t.Cleanup(func() { anchorTimes = saved })
	if got := linkedHeader(ahead[0], 61, chain[60], stakeSnapshots{}, anchorTimes(chain[60])); got != linkedDeferred {
		t.Fatalf("setup: linkedHeader without anchors = %d, want linkedDeferred", got)
	}
	if top, bodies := verifiedAheadTop(ahead, heightsFrom(61, 3), 60); top != 60 || len(bodies) != 0 {
		t.Fatalf("verifiedAheadTop deferred a difficulty: top %d (%d bodies), want 60", top, len(bodies))
	}
}
