package syncServices

import (
	"bytes"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/message"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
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

// n01Clock is the verified-ahead record's clock in these tests, so its TTL
// and the catch-up grace pass without sleeping.
type n01Clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *n01Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *n01Clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// withN01Clock installs a settable clock for the verified-ahead record and
// starts from no record.
func withN01Clock(t *testing.T) *n01Clock {
	t.Helper()
	c := &n01Clock{now: time.Now()}
	restore := common.SetVerifiedAheadClockForTest(c.Now)
	common.ClearVerifiedAhead()
	syncModeFromEvidence.Store(false)
	t.Cleanup(func() {
		restore()
		common.ClearVerifiedAhead()
		syncModeFromEvidence.Store(false)
	})
	return c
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
	clock := withN01Clock(t)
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
	clock.advance(common.VerifiedAheadTTL + time.Second)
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
	withN01Clock(t)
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
	clock := withN01Clock(t)
	n := int(common.SyncedTolerance + 1)
	batch := aheadBatch(t, k, chain[60], n) // 61..65
	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, shMessage(heightsFrom(61, n), batch))
	if !common.IsBehindNetwork() {
		t.Fatal("the first batch did not make the node count as behind")
	}
	clock.advance(common.VerifiedAheadTTL + time.Second)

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
	withN01Clock(t)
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
			withN01Clock(t)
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

// withAppliedFunds makes the sync handler apply fixture blocks, which carry
// no state commitment, as if their transfers applied.
func withAppliedFunds(t *testing.T) {
	t.Helper()
	saved := applyBlockFunds
	applyBlockFunds = func(*blocks.Block, blocks.Block, *transactionsPool.MerkleTree, bool) error { return nil }
	t.Cleanup(func() { applyBlockFunds = saved })
	if statistics.GetStatsManager() == nil {
		statistics.InitStatsManager() // the handler refreshes stats after a batch
	}
}

// assertBehindAndSyncing fails unless the node counts as behind and is in
// sync mode - the two switches that stop nonces, production and live blocks.
func assertBehindAndSyncing(t *testing.T, when string, want bool) {
	t.Helper()
	if b, s := common.IsBehindNetwork(), common.IsSyncing.Load(); b != want || s != want {
		t.Fatalf("%s: IsBehindNetwork=%v IsSyncing=%v, want both %v", when, b, s, want)
	}
}

// A node two batches behind stays behind across the batch boundary: the
// catch-up grace holds after the first batch is applied, and neither a
// zero-stake peer's 'hi' at our height nor an unsolicited empty sh ends it.
// The second batch re-arms and applies; the serving peer's empty answer at
// the tip ends the catch-up.
func TestBehindThroughoutMultiBatchCatchUp(t *testing.T) {
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	withN01Node(t)
	withFreshMissingTx(t)
	withN01Clock(t)
	withAppliedFunds(t)
	b1 := h2Branch(t, k, chain[60], 6, 0) // 61..66
	b2 := h2Branch(t, k, b1[5], 6, 0)     // 67..72
	stranger := [4]byte{203, 0, 113, 212}
	forgetHeaderRequests(stranger)

	recordHeaderRequest(requestedPeer, 60, 72)
	OnMessage(requestedPeer, shMessage(heightsFrom(60, 7), append([]blocks.Block{chain[60]}, b1...)))
	if h := common.GetHeight(); h != 66 {
		t.Fatalf("first batch: height %d, want 66", h)
	}
	assertBehindAndSyncing(t, "after the first batch is applied", true)

	OnMessage(stranger, n01Hi(66, b1[5].BlockHash.GetBytes()))
	assertBehindAndSyncing(t, "after a zero-stake peer's hi at our height", true)
	OnMessage(stranger, shMessage(nil, nil))
	assertBehindAndSyncing(t, "after an unsolicited empty sh", true)
	recordHeaderRequest(stranger, 66, 80)
	OnMessage(stranger, shMessage(nil, nil))
	assertBehindAndSyncing(t, "after another peer's empty answer to our request", true)

	recordHeaderRequest(requestedPeer, 66, 80)
	OnMessage(requestedPeer, shMessage(heightsFrom(66, 7), append([]blocks.Block{b1[5]}, b2...)))
	if h := common.GetHeight(); h != 72 {
		t.Fatalf("second batch: height %d, want 72", h)
	}
	assertBehindAndSyncing(t, "after the second batch is applied", true)

	recordHeaderRequest(requestedPeer, 72, 92)
	OnMessage(requestedPeer, shMessage(nil, nil))
	assertBehindAndSyncing(t, "after the serving peer's empty answer at the tip", false)
}

// n01Body is a requested transaction body: a keyless transfer, stored by the
// bx handler while syncing.
func n01Body(t *testing.T, marker byte) transactionsDefinition.Transaction {
	t.Helper()
	var sender, recipient common.Address
	sender.ByteValue[0], recipient.ByteValue[0] = 0xAB, marker
	sig, err := common.GetSignatureFromBytes(make([]byte, common.SignatureLength()), sender)
	if err != nil {
		t.Fatal(err)
	}
	tx := transactionsDefinition.Transaction{
		TxParam:   transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender, SendingTime: 1, Nonce: int64(marker)},
		TxData:    transactionsDefinition.TxData{Recipient: recipient, Amount: 1000},
		Signature: sig,
		Height:    5, GasPrice: 1,
	}
	tx.GasUsage = tx.MinGasUsage() // within Verify's bounds, as every listed body is
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	return tx
}

func n01Bx(txs ...transactionsDefinition.Transaction) []byte {
	m := message.TransactionsMessage{
		BaseMessage:       message.BaseMessage{Head: []byte("bx"), ChainID: common.GetChainID()},
		TransactionsBytes: map[[2]byte][][]byte{},
	}
	for _, tx := range txs {
		m.TransactionsBytes[[2]byte{'T', 'T'}] = append(m.TransactionsBytes[[2]byte{'T', 'T'}], tx.GetBytes())
	}
	return m.GetBytes()
}

// bodyBatch is a verified-ahead batch 61..65 by k on our block 60 whose
// first block lists n requested bodies, and those bodies.
func bodyBatch(t *testing.T, k *h2Key, tip blocks.Block, n int, marker byte) ([]blocks.Block, []transactionsDefinition.Transaction) {
	t.Helper()
	bodies := make([]transactionsDefinition.Transaction, 0, n)
	hashes := make([]common.Hash, 0, n)
	for i := 0; i < n; i++ {
		b := n01Body(t, marker+byte(i))
		bodies, hashes = append(bodies, b), append(hashes, b.Hash)
	}
	first := h2BlockWithTxs(t, k, tip, 0, hashes)
	return append([]blocks.Block{first}, h2Branch(t, k, first, 4, 0)...), bodies
}

// withBodyFetch prepares the node at 60 with an eligible producer, the
// record's clock and a clean expected-body set.
func withBodyFetch(t *testing.T) ([]blocks.Block, *h2Key, *n01Clock) {
	t.Helper()
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	withN01Node(t)
	withFreshMissingTx(t)
	clock := withN01Clock(t)
	transactionServices.ClearExpectedTxBodies()
	t.Cleanup(transactionServices.ClearExpectedTxBodies)
	return chain, k, clock
}

var bodyServer = [4]byte{203, 0, 113, 213}

// Requested bodies of the verified batch arriving over longer than
// VerifiedAheadTTL keep the node behind while they keep coming; once none
// has come for the TTL the record lapses and the sync loop leaves sync mode.
func TestVerifiedAheadRenewedByProgress(t *testing.T) {
	chain, k, clock := withBodyFetch(t)
	batch, bodies := bodyBatch(t, k, chain[60], 2, 1)
	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, shMessage(heightsFrom(61, 5), batch))
	assertBehindAndSyncing(t, "after the verified batch", true)

	// A body every 80 s carries the node 160 s, past one TTL.
	for i := range bodies {
		clock.advance(80 * time.Second)
		releaseLapsedSyncMode()
		assertBehindAndSyncing(t, fmt.Sprintf("%d s after the batch, before body %d", 80*(i+1), i+1), true)
		transactionServices.OnMessage(bodyServer, n01Bx(bodies[i]))
	}

	clock.advance(common.VerifiedAheadTTL - time.Second)
	releaseLapsedSyncMode()
	assertBehindAndSyncing(t, "just under VerifiedAheadTTL after the last body", true)
	clock.advance(2 * time.Second)
	releaseLapsedSyncMode()
	assertBehindAndSyncing(t, "VerifiedAheadTTL after the last body", false)
}

// A body of the verified batch renews the record past its first TTL.
func TestVerifiedBatchBodiesRenew(t *testing.T) {
	chain, k, clock := withBodyFetch(t)
	batch, bodies := bodyBatch(t, k, chain[60], 1, 0x21)
	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, shMessage(heightsFrom(61, 5), batch))

	clock.advance(80 * time.Second)
	transactionServices.OnMessage(bodyServer, n01Bx(bodies[0]))
	clock.advance(80 * time.Second)
	releaseLapsedSyncMode()
	assertBehindAndSyncing(t, "160 s after the batch, 80 s after its body", true)
}

// Bodies a merely signed header lists - here a registered key that is not an
// eligible producer, whose block on our tip fills the request set - are
// stored but are no progress on the verified record: it lapses at its TTL.
func TestUnverifiedBatchBodiesDoNotRenew(t *testing.T) {
	chain, k, clock := withBodyFetch(t)
	batch, _ := bodyBatch(t, k, chain[60], 1, 0x31)
	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, shMessage(heightsFrom(61, 5), batch))
	assertBehindAndSyncing(t, "after the verified batch", true)

	// The producer's h+1 header that does not link (another difficulty):
	// fetched as the fallback, not verified.
	fakeBodies := []transactionsDefinition.Transaction{n01Body(t, 0x41)}
	fake := []blocks.Block{fallbackOnlyBlock(t, k, chain[60], []common.Hash{fakeBodies[0].Hash})}
	other := [4]byte{203, 0, 113, 214}
	forgetHeaderRequests(other)
	t.Cleanup(func() { forgetHeaderRequests(other) })
	recordHeaderRequest(other, 60, 70)
	OnMessage(other, shMessage(heightsFrom(61, 1), fake[:1]))

	clock.advance(80 * time.Second)
	transactionServices.OnMessage(bodyServer, n01Bx(fakeBodies[0]))
	if _, err := transactionsDefinition.LoadFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], fakeBodies[0].Hash.GetBytes()); err != nil {
		t.Fatal("the requested body of the signed header was not stored:", err)
	}
	clock.advance(common.VerifiedAheadTTL - 80*time.Second + time.Second)
	releaseLapsedSyncMode()
	assertBehindAndSyncing(t, "VerifiedAheadTTL after the verified batch, with only unverified bodies since", false)
}

// Body arrivals alone, with no block of the batch applied, keep the record
// no longer than VerifiedBodyFetchLimit after it was armed.
func TestBodyOnlyRenewalStopsAtFetchLimit(t *testing.T) {
	chain, k, clock := withBodyFetch(t)
	batch, bodies := bodyBatch(t, k, chain[60], 5, 0x51)
	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, shMessage(heightsFrom(61, 5), batch))

	elapsed := time.Duration(0)
	for i := 0; elapsed+80*time.Second < common.VerifiedBodyFetchLimit; i++ {
		clock.advance(80 * time.Second)
		elapsed += 80 * time.Second
		transactionServices.OnMessage(bodyServer, n01Bx(bodies[i]))
		releaseLapsedSyncMode()
		assertBehindAndSyncing(t, fmt.Sprintf("%s after the batch, body %d just stored", elapsed, i+1), true)
	}
	clock.advance(common.VerifiedBodyFetchLimit - elapsed + time.Second)
	releaseLapsedSyncMode()
	assertBehindAndSyncing(t, "past VerifiedBodyFetchLimit with bodies still arriving", false)
}

// The catch-up grace expires unanswered: the node is no longer behind and
// the sync loop leaves sync mode.
func TestCatchUpGraceExpires(t *testing.T) {
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	withN01Node(t)
	withFreshMissingTx(t)
	clock := withN01Clock(t)
	withAppliedFunds(t)
	b1 := h2Branch(t, k, chain[60], 6, 0) // 61..66

	recordHeaderRequest(requestedPeer, 60, 72)
	OnMessage(requestedPeer, shMessage(heightsFrom(60, 7), append([]blocks.Block{chain[60]}, b1...)))
	assertBehindAndSyncing(t, "right after the batch is applied", true)

	clock.advance(common.CatchUpGrace - time.Second)
	releaseLapsedSyncMode()
	assertBehindAndSyncing(t, "within the catch-up grace", true)

	clock.advance(2 * time.Second)
	releaseLapsedSyncMode()
	assertBehindAndSyncing(t, "after the catch-up grace expired unanswered", false)
}
