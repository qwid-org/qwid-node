package syncServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
)

// countBodyScans counts the full scans (missingBodies) and the early-exit
// checks (anyBodyMissing) of the sh batch loop until t ends.
func countBodyScans(t *testing.T) (full, early *int) {
	t.Helper()
	full, early = new(int), new(int)
	savedFull, savedAny := missingBodies, anyBodyMissing
	missingBodies = func(b blocks.Block) [][]byte { *full++; return savedFull(b) }
	anyBodyMissing = func(b blocks.Block) bool { *early++; return savedAny(b) }
	t.Cleanup(func() { missingBodies, anyBodyMissing = savedFull, savedAny })
	return full, early
}

// R2-NETWORK-04 follow-up: a header whose bodies this node will not fetch -
// an h+1 header whose producer is not eligible on our tip, or one above h+1
// outside the verified run - stops the batch when a body is missing. It used
// to look every listed hash up first (up to 5,000 x 3 pool lookups and 2
// database reads); now the check stops at the first missing body. A
// complete refused header still counts as complete
// (TestCompleteFallbackHeaderAppliesWithoutASlot).
func TestRefusedHeaderIsNotScannedInFull(t *testing.T) {
	t.Run("stake-less h+1 header", func(t *testing.T) {
		chain, _, _ := withBodyFetch(t)
		src := [4]byte{203, 0, 113, 64}
		forgetHeaderRequests(src)
		t.Cleanup(func() { forgetHeaderRequests(src) })
		full, early := countBodyScans(t)
		forged := h2BlockWithTxs(t, newH2Key(t), chain[60], 0, bogusHashes(int(common.MaxTransactionsPerBlock), 0xC1))
		recordHeaderRequest(src, 60, 70)
		OnMessage(src, shMessage(heightsFrom(60, 2), []blocks.Block{chain[60], forged}))
		if *full != 0 || *early != 1 {
			t.Fatalf("a refused h+1 header listing %d hashes: %d full scan(s), %d early check(s); want 0 and 1",
				common.MaxTransactionsPerBlock, *full, *early)
		}
		pendingMissing(t, 0, "a stake-less key's h+1 header")
	})
	t.Run("header above h+1 outside the run", func(t *testing.T) {
		chain, k, _ := withBodyFetch(t)
		full, early := countBodyScans(t)
		first := fallbackOnlyBlock(t, k, chain[60], bogusHashes(3, 0xC2))
		second := signedForkBlockWithTxs(t, 62, first, bogusHashes(int(common.MaxTransactionsPerBlock), 0xC3))
		recordHeaderRequest(requestedPeer, 60, 70)
		OnMessage(requestedPeer, shMessage([]int64{61, 62}, []blocks.Block{first, second}))
		if *full != 1 || *early != 1 {
			t.Fatalf("the h+1 fallback header and a refused header above it: %d full scan(s), %d early check(s); want 1 and 1", *full, *early)
		}
		pendingMissing(t, 3, "the h+1 fallback header only")
	})
}
