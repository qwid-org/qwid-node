package syncServices

import (
	"errors"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
)

// AUD-FINAL I1: a competing block refused on a verdict that depends on OUR
// state - a branch this node gave up on, no staking snapshot near the parent,
// a producer judged on our nearest older snapshot - does not charge the peer
// that served it. Only a failure of the block itself does.

func countForkPenalties(t *testing.T) *int {
	t.Helper()
	n := new(int)
	saved := penalizeForkSource
	penalizeForkSource = func([4]byte) { *n++ }
	t.Cleanup(func() { penalizeForkSource = saved })
	return n
}

func TestI1AbandonedBranchRefusedWithoutPenalty(t *testing.T) {
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	calls := countForkPenalties(t)
	saved := isAbandonedFork
	isAbandonedFork = func([]byte) bool { return true }
	t.Cleanup(func() { isAbandonedFork = saved })
	branch := h2Branch(t, k, chain[58], 3, 0) // stronger, valid
	recordHeaderRequest(requestedPeer, 50, 70)

	OnMessage(requestedPeer, shMessage(heightsFrom(59, 3), branch))

	assertChainIntact(t, 60)
	if *calls != 0 {
		t.Fatalf("a branch refused as abandoned charged its peer %d time(s)", *calls)
	}
}

func TestI1MissingSnapshotRefusedWithoutPenalty(t *testing.T) {
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	calls := countForkPenalties(t)
	saved := readStakingSnapshotNear
	readStakingSnapshotNear = func(int64, int64) (*account.StakingSnapshot, error) {
		return nil, errors.New("no staking snapshot")
	}
	t.Cleanup(func() { readStakingSnapshotNear = saved })
	branch := h2Branch(t, k, chain[58], 3, 0)
	recordHeaderRequest(requestedPeer, 50, 70)

	OnMessage(requestedPeer, shMessage(heightsFrom(59, 3), branch))

	assertChainIntact(t, 60)
	if *calls != 0 {
		t.Fatalf("a missing snapshot of ours charged the peer %d time(s)", *calls)
	}
}

func TestI1IneligibleProducerRefusedWithoutPenalty(t *testing.T) {
	var stranger *h2Key
	chain, _ := withH2Chain(t, func() *h2Key {
		stranger = newH2Key(t) // registered, no stake in OUR snapshot
		return newH2Key(t)
	})
	calls := countForkPenalties(t)
	branch := h2Branch(t, stranger, chain[58], 4, 0)
	recordHeaderRequest(requestedPeer, 50, 70)

	OnMessage(requestedPeer, shMessage(heightsFrom(59, 4), branch))

	assertChainIntact(t, 60)
	if *calls != 0 {
		t.Fatalf("eligibility judged on our snapshot charged the peer %d time(s)", *calls)
	}
}

func TestI1IntrinsicFailureStillCharged(t *testing.T) {
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	calls := countForkPenalties(t)
	branch := h2Branch(t, k, chain[58], 4, 7) // wrong declared difficulty
	recordHeaderRequest(requestedPeer, 50, 70)

	OnMessage(requestedPeer, shMessage(heightsFrom(59, 4), branch))

	assertChainIntact(t, 60)
	if *calls != 1 {
		t.Fatalf("an intrinsically invalid competing block charged its peer %d time(s), want 1", *calls)
	}
}

// The operator warning fires when most live peers serve the refused branch.
func TestI1BranchServedByMost(t *testing.T) {
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	branch := h2Branch(t, k, chain[58], 3, 0)
	peerHeightClaimsMutex.Lock()
	saved := peerHeightClaims
	peerHeightClaims = map[[4]byte]peerHeightClaim{}
	peerHeightClaimsMutex.Unlock()
	t.Cleanup(func() {
		peerHeightClaimsMutex.Lock()
		peerHeightClaims = saved
		peerHeightClaimsMutex.Unlock()
	})
	claim := func(ip byte, b blocks.Block) {
		recordPeerHeightClaim([4]byte{198, 51, 100, ip}, b.GetHeader().Height, b.BlockHash.GetBytes())
	}
	claim(1, branch[2])
	claim(2, chain[60])
	if branchServedByMost(branch) {
		t.Fatal("one of two peers is not most")
	}
	claim(3, branch[1])
	if !branchServedByMost(branch) {
		t.Fatal("two of three peers on the refused branch not seen as most")
	}
	// A claim that expired does not count.
	peerHeightClaimsMutex.Lock()
	c := peerHeightClaims[[4]byte{198, 51, 100, 3}]
	c.timestamp = time.Now().Add(-2 * ClaimExpiryDuration)
	peerHeightClaims[[4]byte{198, 51, 100, 3}] = c
	peerHeightClaimsMutex.Unlock()
	if branchServedByMost(branch) {
		t.Fatal("an expired claim counted")
	}
}
