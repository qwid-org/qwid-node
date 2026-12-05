package syncServices

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/message"
)

// Audit 2026-12-05 NETWORK-01: a height claim in a peer's 'hi' is proof of
// nothing, yet two source addresses claiming a few blocks more made
// IsBehindNetwork true for the 90 s life of a claim, and one claim within
// MaxHeightJumpWithoutConsensus set IsSyncing - each of which stops nonces,
// block production and live block adoption. A claim may now make the node ask
// for headers, never stop it: only headers it verified above its own tip, or
// the operator's HEIGHT_OF_NETWORK, make it "behind".

var n01Genesis = bytes.Repeat([]byte{0x5A}, 32)

// n01Hi is a 'hi' from a peer at height with tip hash lb, on our genesis.
func n01Hi(height int64, lb []byte) []byte {
	m := message.TransactionsMessage{
		BaseMessage:       message.BaseMessage{Head: []byte("hi"), ChainID: common.GetChainID()},
		TransactionsBytes: map[[2]byte][][]byte{},
	}
	m.TransactionsBytes[[2]byte{'L', 'H'}] = [][]byte{common.GetByteInt64(height)}
	m.TransactionsBytes[[2]byte{'L', 'B'}] = [][]byte{lb}
	m.TransactionsBytes[[2]byte{'G', 'B'}] = [][]byte{n01Genesis}
	return m.GetBytes()
}

// withN01Node pins what the 'hi' handler reads besides the message: our
// address and genesis, no HEIGHT_OF_NETWORK, a fresh claim table, a capture
// of what is sent, and IsSyncing false at the start and restored afterwards.
func withN01Node(t *testing.T) chan []byte {
	t.Helper()
	withMyIP(t, [4]byte{10, 0, 0, 7})
	withGenesisHash(t, n01Genesis)
	savedHint := common.CurrentHeightOfNetwork
	common.CurrentHeightOfNetwork = 0
	savedSyncing := common.IsSyncing.Load()
	common.IsSyncing.Store(false)
	peerHeightClaimsMutex.Lock()
	savedClaims := peerHeightClaims
	peerHeightClaims = map[[4]byte]peerHeightClaim{}
	peerHeightClaimsMutex.Unlock()
	t.Cleanup(func() {
		common.CurrentHeightOfNetwork = savedHint
		common.IsSyncing.Store(savedSyncing)
		peerHeightClaimsMutex.Lock()
		peerHeightClaims = savedClaims
		peerHeightClaimsMutex.Unlock()
		updateSyncTarget()
	})
	return withSyncSendChannel(t)
}

// forgetHeaderRequests clears addr's header-request throttle and outstanding
// requests, so a test sees only what it causes itself.
func forgetHeaderRequests(addr [4]byte) {
	lastHeaderRequestMutex.Lock()
	delete(lastHeaderRequest, addr)
	lastHeaderRequestMutex.Unlock()
	clearHeaderRequests(addr)
}

func hasHeaderRequest(addr [4]byte) bool {
	pendingHeaderRequestsMutex.Lock()
	defer pendingHeaderRequestsMutex.Unlock()
	return len(pendingHeaderRequests[addr]) > 0
}

// The audit's run: five honest peers at our height 30, then one 'hi' each
// from two addresses claiming 35. Neither the claims nor the header requests
// they cause may stop production.
func TestHeightClaimsFromTwoIPsDoNotStopProduction(t *testing.T) {
	chain := withChainAt30(t)
	withN01Node(t)
	ours := chain[30].BlockHash.GetBytes()
	for i := byte(1); i <= 5; i++ {
		OnMessage([4]byte{198, 51, 100, i}, n01Hi(30, ours))
	}
	for i := byte(1); i <= 2; i++ {
		liar := [4]byte{203, 0, 113, 200 + i}
		forgetHeaderRequests(liar)
		OnMessage(liar, n01Hi(35, bytes.Repeat([]byte{0xEE}, 32)))
	}

	if common.IsBehindNetwork() {
		t.Fatal("two addresses claiming 35 made the node at 30 count as behind the network")
	}
	if common.IsSyncing.Load() {
		t.Fatal("two addresses claiming 35 set IsSyncing")
	}
}

// One address claiming one block more: the node asks it for headers, and
// keeps producing.
func TestSingleClaimDoesNotSetIsSyncing(t *testing.T) {
	withChainAt30(t)
	withN01Node(t)
	peer := [4]byte{203, 0, 113, 210}
	forgetHeaderRequests(peer)
	t.Cleanup(func() { forgetHeaderRequests(peer) })

	OnMessage(peer, n01Hi(31, bytes.Repeat([]byte{0xEF}, 32)))

	if common.IsSyncing.Load() {
		t.Fatal("a single claim of height+1 set IsSyncing")
	}
	if !hasHeaderRequest(peer) {
		t.Fatal("the claim did not make the node ask the peer for headers")
	}
}

// withVerifiedAheadTTL shortens common.VerifiedAheadTTL and starts from no
// verified-ahead record.
func withVerifiedAheadTTL(t *testing.T, ttl time.Duration) {
	t.Helper()
	saved := common.VerifiedAheadTTL
	common.VerifiedAheadTTL = ttl
	common.ClearVerifiedAhead()
	t.Cleanup(func() {
		common.VerifiedAheadTTL = saved
		common.ClearVerifiedAhead()
	})
}

// aheadBatch is n authentic headers by k on top of tip, the first listing
// two transactions we do not hold, so the batch is verified but not applied.
func aheadBatch(t *testing.T, k *h2Key, tip blocks.Block, n int) []blocks.Block {
	t.Helper()
	first := h2BlockWithTxs(t, k, tip, 0, bogusHashes(2, 0xA1))
	return append([]blocks.Block{first}, h2Branch(t, k, first, n-1, 0)...)
}

// A batch of linked, authentic headers from an eligible producer reaching
// SyncedTolerance+1 above our height is proof we are behind: production stops
// until our height reaches it or VerifiedAheadTTL passes.
func TestVerifiedHeaderBatchAheadStopsProduction(t *testing.T) {
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	withN01Node(t)
	withFreshMissingTx(t)
	withVerifiedAheadTTL(t, time.Second)
	n := int(common.SyncedTolerance + 1)
	batch := aheadBatch(t, k, chain[60], n) // 61..65
	recordHeaderRequest(requestedPeer, 60, 70)

	OnMessage(requestedPeer, shMessage(heightsFrom(61, n), batch))

	if h := common.GetHeight(); h != 60 {
		t.Fatalf("height %d: the batch was applied, the test needs it waiting for its transactions", h)
	}
	if !common.IsBehindNetwork() {
		t.Fatal("verified headers 5 above our tip did not make the node count as behind")
	}
	if !common.IsSyncing.Load() {
		t.Fatal("verified headers above our tip did not set IsSyncing")
	}
	common.SetHeight(65)
	if common.IsBehindNetwork() {
		t.Fatal("still behind once our height reached the verified headers")
	}
	common.SetHeight(60)
	if !common.IsBehindNetwork() {
		t.Fatal("the verified-ahead record lapsed before its TTL")
	}
	time.Sleep(common.VerifiedAheadTTL + 100*time.Millisecond)
	if common.IsBehindNetwork() {
		t.Fatal("still behind after VerifiedAheadTTL passed")
	}
}

// Headers signed by a registered key that is not an eligible producer prove
// nothing about the network: they do not stop production.
func TestHeadersFromIneligibleProducerDoNotStopProduction(t *testing.T) {
	chain, _ := withH2Chain(t, func() *h2Key { return nil })
	k := newH2Key(t) // registered, not staked
	withN01Node(t)
	withFreshMissingTx(t)
	withVerifiedAheadTTL(t, time.Minute)
	n := int(common.SyncedTolerance + 1)
	batch := aheadBatch(t, k, chain[60], n)
	recordHeaderRequest(requestedPeer, 60, 70)

	OnMessage(requestedPeer, shMessage(heightsFrom(61, n), batch))

	if common.IsBehindNetwork() {
		t.Fatal("headers from an ineligible producer made the node count as behind")
	}
	if common.IsSyncing.Load() {
		t.Fatal("headers from an ineligible producer set IsSyncing")
	}
}

// The same headers shown again, with our height unchanged, do not extend a
// lapsed record; new headers above it do.
func TestVerifiedAheadNotReArmedWithoutProgress(t *testing.T) {
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	withN01Node(t)
	withFreshMissingTx(t)
	withVerifiedAheadTTL(t, 500*time.Millisecond)
	n := int(common.SyncedTolerance + 1)
	batch := aheadBatch(t, k, chain[60], n) // 61..65
	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, shMessage(heightsFrom(61, n), batch))
	if !common.IsBehindNetwork() {
		t.Fatal("the first batch did not make the node count as behind")
	}
	time.Sleep(common.VerifiedAheadTTL + 100*time.Millisecond)

	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, shMessage(heightsFrom(61, n), batch))
	if common.IsBehindNetwork() {
		t.Fatal("the same headers re-armed a lapsed record while our height stood still")
	}

	longer := append(batch, h2Block(t, k, batch[n-1], 0)) // 61..66
	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, shMessage(heightsFrom(61, n+1), longer))
	if !common.IsBehindNetwork() {
		t.Fatal("new verified headers above the lapsed record did not re-arm it")
	}
}

// The operator's HEIGHT_OF_NETWORK still stops production below it, with no
// batch and no claim, and a 'hi' at our height does not lift it.
func TestOperatorHeightOfNetworkStillGates(t *testing.T) {
	chain := withChainAt30(t)
	withN01Node(t)
	withVerifiedAheadTTL(t, time.Minute)
	common.CurrentHeightOfNetwork = 100

	if !common.IsBehindNetwork() {
		t.Fatal("node at 30 below HEIGHT_OF_NETWORK 100 does not count as behind")
	}
	OnMessage([4]byte{198, 51, 100, 9}, n01Hi(30, chain[30].BlockHash.GetBytes()))
	if !common.IsSyncing.Load() {
		t.Fatal("below HEIGHT_OF_NETWORK a 'hi' left IsSyncing unset")
	}
	common.SetHeight(100)
	if common.IsBehindNetwork() {
		t.Fatal("still behind at the HEIGHT_OF_NETWORK height")
	}
}

// A node really behind - cold start or restart after downtime - still stops
// producing and syncs: the peer's 'hi' makes it ask for headers, and their
// answer, once verified, stops production and fetches the transactions.
// With HEIGHT_OF_NETWORK set it is behind before any batch arrives.
func TestColdNodeBehindStillSyncs(t *testing.T) {
	for _, hint := range []int64{0, 65} {
		t.Run(fmt.Sprintf("HEIGHT_OF_NETWORK=%d", hint), func(t *testing.T) {
			chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
			withN01Node(t)
			withFreshMissingTx(t)
			withVerifiedAheadTTL(t, time.Minute)
			common.CurrentHeightOfNetwork = hint
			n := int(common.SyncedTolerance + 1)
			batch := aheadBatch(t, k, chain[60], n) // 61..65
			peer := [4]byte{203, 0, 113, 211}
			forgetHeaderRequests(peer)
			t.Cleanup(func() { forgetHeaderRequests(peer) })

			OnMessage(peer, n01Hi(65, batch[n-1].BlockHash.GetBytes()))
			if !hasHeaderRequest(peer) {
				t.Fatal("the 'hi' of a peer ahead did not make the node ask it for headers")
			}
			if got, want := common.IsBehindNetwork(), hint > 0; got != want {
				t.Fatalf("before any batch IsBehindNetwork = %v, want %v", got, want)
			}

			OnMessage(peer, shMessage(heightsFrom(61, n), batch))
			if !common.IsBehindNetwork() || !common.IsSyncing.Load() {
				t.Fatalf("after a verified batch ahead: IsBehindNetwork=%v IsSyncing=%v, want both true",
					common.IsBehindNetwork(), common.IsSyncing.Load())
			}
			if got := outstandingMissingTxCount(); got != 2 {
				t.Fatalf("missing transactions requested: %d, want the batch's 2", got)
			}
		})
	}
}
