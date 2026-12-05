package syncServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/message"
	"github.com/qwid-org/qwid-node/services"
)

// Audit 2026-12-04 H2 (c): a valid, stronger branch is still adopted - the
// node rewinds to the common ancestor - and the blocks it removes are kept
// until the branch passes the old height (services.RewindForFork).

func assertAdoptedAt(t *testing.T, ancestor int64) {
	t.Helper()
	if h := common.GetHeight(); h != ancestor {
		t.Fatalf("height after adopting a stronger branch = %d, want the common ancestor %d", h, ancestor)
	}
	if !services.HasKeptSuffix() {
		t.Fatal("the blocks removed by the fork rewind were not kept")
	}
}

func TestH2StrongerBranchIsAdopted(t *testing.T) {
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	branch := h2Branch(t, k, chain[58], 3, 0) // 59..61: longer than ours
	recordHeaderRequest(requestedPeer, 50, 70)

	OnMessage(requestedPeer, shMessage(heightsFrom(59, 3), branch))

	assertAdoptedAt(t, 58)
}

// A fork deeper than the batch: the batch shows the branch above our height,
// the answer to the fork request locates the fork point but lies below our
// height. The evidence carried with the request is what lets it be adopted.
func TestH2StrongerDeepBranchIsAdoptedThroughTheForkWalk(t *testing.T) {
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	branch := h2Branch(t, k, chain[49], 12, 0) // 50..61
	recordHeaderRequest(requestedPeer, 50, 70)
	out := withSyncSendChannel(t)

	OnMessage(requestedPeer, shMessage(heightsFrom(59, 3), branch[9:]))
	assertChainIntact(t, 60)

	var from, to int64
	select {
	case sent := <-out:
		ok, amsg := message.CheckValidMessage(sent[4:])
		if !ok || string(amsg.GetHead()) != "gh" {
			t.Fatalf("expected a gh request, got %q", sent)
		}
		from = common.GetInt64FromByte(amsg.GetTransactionsBytes()[[2]byte{'B', 'H'}][0])
		to = common.GetInt64FromByte(amsg.GetTransactionsBytes()[[2]byte{'E', 'H'}][0])
	default:
		t.Fatal("no fork header request was sent")
	}
	if from > 50 || to < 59 {
		t.Fatalf("fork request %d..%d does not cover the fork point 50 and the batch's first block", from, to)
	}
	answer := append([]blocks.Block{}, chain[from:50]...)
	answer = append(answer, branch[:to-49]...)

	OnMessage(requestedPeer, shMessage(heightsFrom(from, len(answer)), answer))

	assertAdoptedAt(t, 49)
}
