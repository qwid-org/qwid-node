package transactionServices

import (
	"crypto/rand"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/tcpip"
)

// R4-NETWORK-04 (fix plan 06): the live st expectations are kept per
// producing delegated account. Port of run 4's
// TestResearchR4LiveCandidateBindingDropsAnHonestBlocksBodies: another
// producer's block tracked at the same height no longer drops an honest
// block's expectations, so its st answer is still stored past the full pool.
func TestAnotherProducersCandidateKeepsLiveExpectations(t *testing.T) {
	addr := [4]byte{203, 0, 113, 130}
	k := admitSender(t, 1_000_000_000_000)
	fillPool(t, 2, 2, 5)
	clearLiveExpected()
	t.Cleanup(clearLiveExpected)
	tx := k.signed(t, pricedTransfer(k, 1, 1)) // price 1: cannot outbid a price-5 pool
	hash := tx.Hash.GetBytes()
	honest, other := common.Hash{2}, common.Hash{3}
	TrackLiveCandidate(1, honest)
	expectLiveBodies([][]byte{hash})
	TrackLiveCandidate(2, other) // another producer's block at the height
	if !liveExpected(hash) {
		t.Fatal("tracking another producer's block dropped the honest block's live expectations")
	}
	OnMessage(addr, m1Gossip(t, tcpip.TransactionTopic, tx))
	if !inD0(hash) {
		t.Fatal("the honest block's st answer was not stored past the full pool")
	}

	// The other producer's block is refused or applied: the honest block's
	// hashes stay; the honest block's own discard forgets them.
	more := randomHashes(2)
	expectLiveBodies(more[:1]) // asked for the other block
	TrackLiveCandidate(1, honest)
	expectLiveBodies(more) // the honest block lists more[0] too
	DiscardLiveCandidate(other)
	if !liveExpected(more[0]) || !liveExpected(more[1]) {
		t.Fatal("discarding another producer's block forgot hashes the honest block lists")
	}
	DiscardLiveCandidate(honest)
	if liveExpected(more[0]) || liveExpected(more[1]) {
		t.Fatal("the honest block's discard kept its hashes")
	}
}

// One producer's variants keep one entry (R3-NETWORK-03 stays closed): port
// of run 4's TestResearchR3LiveCandidateVariants.
func TestOneProducersVariantsKeepOneLiveEntry(t *testing.T) {
	clearLiveExpected()
	t.Cleanup(clearLiveExpected)
	per := int(common.MaxTransactionsPerBlock)
	var last [][]byte
	for i := 0; i < 30; i++ {
		var cand common.Hash
		_, _ = rand.Read(cand[:])
		last = randomHashes(per)
		TrackLiveCandidate(7, cand)
		SendGT([4]byte{203, 0, 113, 121}, last, "st")
	}
	liveBodies.mu.Lock()
	n := len(liveBodies.m)
	liveBodies.mu.Unlock()
	if n > per {
		t.Fatalf("30 variants of one producer's block hold %d live expectations, want at most %d", n, per)
	}
	if !liveExpected(last[0]) || !liveExpected(last[per-1]) {
		t.Fatal("the last variant's hashes are not expected")
	}
}

func randomHashes(n int) [][]byte {
	hs := make([][]byte, n)
	for i := range hs {
		hs[i] = make([]byte, common.HashLength)
		_, _ = rand.Read(hs[i])
	}
	return hs
}
