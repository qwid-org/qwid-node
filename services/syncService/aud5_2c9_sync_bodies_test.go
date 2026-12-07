package syncServices

import (
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Stage 2C task 9: which headers a syncing node fetches bodies for. A sync
// header was acted on once it was signed by any registered key and linked
// to its parent (authenticBatchHeader) - no lottery, no eligible producer -
// so one registered key could make a node fetch and store the bodies of 21
// arbitrary blocks a round. Bodies are now requested for the header right
// above our tip on that check (the stall fallback: our staking snapshot may
// not be able to judge its producer), and above it only for the run of
// headers that pass linkedHeader. Every header's transaction list must hold
// at most MaxTransactionsPerBlock distinct hashes, or the batch is cut there.

func pendingMissing(t *testing.T, want int, why string) {
	t.Helper()
	if got := pendingBodyRequestCount(); got != want {
		t.Fatalf("%s: %d hashes requested, want %d", why, got, want)
	}
}

func TestIneligibleHeaderAboveTipPlusOneRequestsNoBodies(t *testing.T) {
	chain := withChainAt30(t)
	withPubKeyTrie(t)
	withFreshMissingTx(t)
	transactionServices.ClearExpectedTxBodies()
	first := signedForkBlockWithTxs(t, 31, chain[30], bogusHashes(3, 0xB1))
	second := signedForkBlockWithTxs(t, 32, first, bogusHashes(3, 0xB2)) // signed, not eligible
	recordHeaderRequest(requestedPeer, 30, 40)

	OnMessage(requestedPeer, shMessage([]int64{31, 32}, []blocks.Block{first, second}))

	pendingMissing(t, 3, "a signed, ineligible header above h+1")
}

func TestDuplicateHashHeaderRequestsNothing(t *testing.T) {
	chain := withChainAt30(t)
	withPubKeyTrie(t)
	withFreshMissingTx(t)
	transactionServices.ClearExpectedTxBodies()
	dup := bogusHashes(2, 0xB3)
	dup[1] = dup[0]
	b := signedForkBlockWithTxs(t, 31, chain[30], dup)
	recordHeaderRequest(requestedPeer, 30, 40)

	OnMessage(requestedPeer, shMessage([]int64{31}, []blocks.Block{b}))

	pendingMissing(t, 0, "a header listing one hash twice")
}

func TestOversizeHeaderRequestsNothing(t *testing.T) {
	chain := withChainAt30(t)
	withPubKeyTrie(t)
	withFreshMissingTx(t)
	transactionServices.ClearExpectedTxBodies()
	b := signedForkBlockWithTxs(t, 31, chain[30], bogusHashes(int(common.MaxTransactionsPerBlock)+1, 0xB4))
	recordHeaderRequest(requestedPeer, 30, 40)

	OnMessage(requestedPeer, shMessage([]int64{31}, []blocks.Block{b}))

	pendingMissing(t, 0, "a header listing 5001 hashes")
}

// A malformed list cuts the batch: an eligible run 61..63 whose 62 lists a
// hash twice has only 61's bodies requested.
func TestMalformedHeaderCutsTheBatch(t *testing.T) {
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	withN01Node(t)
	withN01Clock(t)
	withFreshMissingTx(t)
	transactionServices.ClearExpectedTxBodies()
	b61 := h2BlockWithTxs(t, k, chain[60], 0, bogusHashes(1, 0xB5))
	dup := bogusHashes(2, 0xB6)
	dup[1] = dup[0]
	b62 := h2BlockWithTxs(t, k, b61, 0, dup)
	b63 := h2BlockWithTxs(t, k, b62, 0, bogusHashes(1, 0xB7))
	recordHeaderRequest(requestedPeer, 60, 70)

	OnMessage(requestedPeer, shMessage(heightsFrom(61, 3), []blocks.Block{b61, b62, b63}))

	pendingMissing(t, 1, "a batch cut at a header with a duplicate hash")
}

// withIneligibleSnapshotAt60 makes our staking snapshot at 60 empty - as a
// snapshot that ranks the producers differently would - while the live state
// keeps the producer.
func withIneligibleSnapshotAt60(t *testing.T) {
	t.Helper()
	account.StakingRWMutex.Lock()
	saved := account.StakingAccounts
	for i := 0; i < 256; i++ {
		account.StakingAccounts[i] = account.StakingAccountsType{AllStakingAccounts: map[[common.AddressLength]byte]account.StakingAccount{}}
	}
	account.StakingRWMutex.Unlock()
	if err := account.StoreStakingAccounts(60); err != nil {
		t.Fatal(err)
	}
	account.StakingRWMutex.Lock()
	account.StakingAccounts = saved
	account.StakingRWMutex.Unlock()
}

// An honest batch whose next block's producer our snapshot cannot judge
// still syncs: the header right above our tip gets its bodies on the
// signature-and-link check, and applies; higher ones wait their turn.
func TestHonestBatchSyncsWhenTipPlusOneIsIneligibleOnOurSnapshot(t *testing.T) {
	chain, k, _ := withBodyFetch(t)
	withAppliedFunds(t)
	withIneligibleSnapshotAt60(t)
	bodies := []transactionsDefinition.Transaction{n01Body(t, 0xC1), n01Body(t, 0xC2), n01Body(t, 0xC3)}
	b61 := h2BlockWithTxs(t, k, chain[60], 0, []common.Hash{bodies[0].Hash})
	b62 := h2BlockWithTxs(t, k, b61, 0, []common.Hash{bodies[1].Hash})
	b63 := h2BlockWithTxs(t, k, b62, 0, []common.Hash{bodies[2].Hash})
	// As served: a header request starts at our tip (headerRequestRange).
	batch := []blocks.Block{chain[60], b61, b62, b63}

	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, shMessage(heightsFrom(60, 4), batch))
	pendingMissing(t, 1, "first round, producer of 61 not eligible on our snapshot")
	if !transactionServices.BodyExpected(bodies[0].Hash.GetBytes()) {
		t.Fatal("the body of the header above our tip was not requested")
	}
	transactionServices.OnMessage(bodyServer, n01Bx(bodies[0]))

	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, shMessage(heightsFrom(60, 4), batch))
	if h := common.GetHeight(); h != 61 {
		t.Fatalf("height %d after the body of 61 arrived, want 61", h)
	}
}

// The bodies of a batch that never applies leave D0 once the window passes,
// through the sync loop's periodic sweep: no block applies here.
func TestBodiesOfBatchThatNeverAppliesAreGone(t *testing.T) {
	chain, k, _ := withBodyFetch(t)
	now := withSweepClocks(t)
	batch, bodies := bodyBatch(t, k, chain[60], 2, 0xC5)
	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, shMessage(heightsFrom(61, 5), batch))
	transactionServices.OnMessage(bodyServer, n01Bx(bodies...))
	for _, b := range bodies {
		if !transactionsDefinition.CheckFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], b.Hash.GetBytes()) {
			t.Fatal("a requested body was not stored")
		}
	}
	*now = now.Add(11 * time.Minute)
	sweepBodiesPeriodically(*now)
	for _, b := range bodies {
		if transactionsDefinition.CheckFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], b.Hash.GetBytes()) {
			t.Fatal("the body of a batch that never applied outlived the window")
		}
	}
}

// A body whose header is acted on again keeps its place: the window is
// renewed while the batch is still being fetched.
func TestReRequestedBatchRenewsItsBodies(t *testing.T) {
	chain, k, _ := withBodyFetch(t)
	now := withSweepClocks(t)
	batch, bodies := bodyBatch(t, k, chain[60], 2, 0xC8) // 61 lists two bodies
	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, shMessage(heightsFrom(61, 5), batch))
	transactionServices.OnMessage(bodyServer, n01Bx(bodies[0])) // the other is late

	*now = now.Add(8 * time.Minute)
	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, shMessage(heightsFrom(61, 5), batch))
	*now = now.Add(3 * time.Minute)
	transactionsPool.SweepAfterBlock()
	if !transactionsDefinition.CheckFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], bodies[0].Hash.GetBytes()) {
		t.Fatal("the body of a batch still being fetched was swept")
	}
}

// withSweepClocks pins the solicited-body window and the sweep to one
// movable time.
func withSweepClocks(t *testing.T) *time.Time {
	t.Helper()
	now := time.Now()
	restore := transactionServices.SetBodyClockForTest(func() time.Time { return now })
	saved := transactionsPool.SweepNow
	transactionsPool.SweepNow = func() time.Time { return now }
	transactionsPool.ResetPeriodicSweepForTest()
	t.Cleanup(func() { restore(); transactionsPool.SweepNow = saved; transactionsPool.ResetPeriodicSweepForTest() })
	return &now
}

// The missing-transaction bookkeeping holds one batch of full blocks: the
// next hash is not requested; a hash whose body came in makes room.
func TestMissingTxBookkeepingIsCapped(t *testing.T) {
	withFreshMissingTx(t)
	transactionServices.ClearExpectedTxBodies()
	t.Cleanup(transactionServices.ClearExpectedTxBodies)
	limit := common.MaxBatchBodies()
	hashes := make([][]byte, 0, limit+1)
	for i := 0; i <= limit; i++ {
		b := make([]byte, common.HashLength)
		b[0], b[1], b[2], b[3] = 0xCB, byte(i>>16), byte(i>>8), byte(i)
		hashes = append(hashes, b)
	}
	now := time.Now()
	due, _, _ := dueMissingTxRequests(hashes, now)
	if len(due) != limit {
		t.Fatalf("%d hashes due, want the cap %d", len(due), limit)
	}
	pendingMissing(t, limit, "after one hash past the cap")
	if transactionServices.TakeExpectedForTest(hashes[limit]) {
		t.Fatal("the hash past the cap is expected")
	}
	// The body of hashes[0] arrived (its expectation consumed): room again.
	transactionServices.TakeExpectedForTest(hashes[0])
	if due, _, _ = dueMissingTxRequests(hashes[limit:], now); len(due) != 1 {
		t.Fatal("a hash whose body came in did not make room")
	}
}

// Fix round 1, item 1: signed-only h+1 headers from one peer - 21 of them,
// 5000 fresh hashes each, never answered - fill one fallback slot, not the
// verified-run set: an honest peer's h+1 and an honest verified run are
// still requested.
func TestFallbackFloodDoesNotStallHonestRequests(t *testing.T) {
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	withN01Node(t)  // restores IsSyncing
	withN01Clock(t) // clears the verified-ahead record the honest run sets
	withFreshMissingTx(t)
	transactionServices.ClearExpectedTxBodies()
	t.Cleanup(transactionServices.ClearExpectedTxBodies)
	attacker, honest, server := [4]byte{203, 0, 113, 90}, [4]byte{203, 0, 113, 91}, [4]byte{203, 0, 113, 92}
	for _, p := range [][4]byte{attacker, honest, server} {
		forgetHeaderRequests(p)
		p := p
		t.Cleanup(func() { forgetHeaderRequests(p) })
	}
	n := int(common.MaxTransactionsPerBlock)
	for round := 0; round <= int(common.NumberOfHashesInBucket); round++ {
		fake := signedForkBlockWithTxs(t, 61, chain[60], bogusHashes(n, byte(0x10+round)))
		recordHeaderRequest(attacker, 60, 70)
		OnMessage(attacker, shMessage(heightsFrom(60, 2), []blocks.Block{chain[60], fake}))
	}
	// Fix round 3: on our unchanged tip the slot kept the first header; the
	// later ones, within fallbackReplaceInterval, were ignored.
	if !transactionServices.BodyExpected(bogusHashes(1, 0x10)[0].GetBytes()) ||
		transactionServices.BodyExpected(bogusHashes(1, 0x11)[0].GetBytes()) {
		t.Error("an early different header replaced the attacker's slot")
	}

	signedOnly := signedForkBlockWithTxs(t, 61, chain[60], bogusHashes(2, 0xE1))
	recordHeaderRequest(honest, 60, 70)
	OnMessage(honest, shMessage(heightsFrom(60, 2), []blocks.Block{chain[60], signedOnly}))
	if !transactionServices.BodyExpected(signedOnly.TransactionsHashes[0].GetBytes()) {
		t.Fatal("an honest peer's h+1 was not requested after the flood")
	}

	run := h2BlockWithTxs(t, k, chain[60], 0, bogusHashes(2, 0xE2))
	recordHeaderRequest(server, 60, 70)
	OnMessage(server, shMessage(heightsFrom(60, 2), []blocks.Block{chain[60], run}))
	if !transactionServices.BodyExpected(run.TransactionsHashes[1].GetBytes()) {
		t.Fatal("an honest verified run was not requested after the flood")
	}
}

// Fix round 1, item 4: a header breaking the list rule charges its peer.
func TestMalformedHashListChargesThePeer(t *testing.T) {
	chain := withChainAt30(t)
	withPubKeyTrie(t)
	withFreshMissingTx(t)
	n := new(int)
	saved := penalizeBatchSource
	penalizeBatchSource = func([4]byte) { *n++ }
	t.Cleanup(func() { penalizeBatchSource = saved })
	dup := bogusHashes(2, 0xB8)
	dup[1] = dup[0]
	b := signedForkBlockWithTxs(t, 31, chain[30], dup)
	recordHeaderRequest(requestedPeer, 30, 40)

	OnMessage(requestedPeer, shMessage([]int64{31}, []blocks.Block{b}))

	if *n != 1 {
		t.Fatalf("a header with a duplicate hash charged its peer %d time(s), want 1", *n)
	}
}

// Fix round 1, item 5: a batch with nothing missing clears only the
// bookkeeping of the hashes it lists, not the expectations of other batches.
func TestCompleteBatchClearsOnlyItsOwnBookkeeping(t *testing.T) {
	chain := withChainAt30(t)
	withPubKeyTrie(t)
	withFreshMissingTx(t)
	transactionServices.ClearExpectedTxBodies()
	t.Cleanup(transactionServices.ClearExpectedTxBodies)
	other := txHash(0x77)
	dueMissingTxRequests([][]byte{other}, time.Now())
	listed := bogusHashes(2, 0xB9)
	for _, h := range listed {
		key := append(append([]byte{}, common.TransactionPoolHashesDBPrefix[:]...), h.GetBytes()...)
		if err := database.MainDB.Put(key, []byte{1}); err != nil {
			t.Fatal(err)
		}
	}
	dueMissingTxRequests([][]byte{listed[0].GetBytes()}, time.Now())
	b := signedForkBlockWithTxs(t, 31, chain[30], listed)
	recordHeaderRequest(requestedPeer, 30, 40)

	OnMessage(requestedPeer, shMessage([]int64{31}, []blocks.Block{b}))

	if !transactionServices.BodyExpected(other) {
		t.Fatal("a complete batch wiped another batch's expectation")
	}
	pendingMissing(t, 1, "after a complete batch")
}

// Fix round 1, item 2: a stored body is renewed only while a header this
// node expects bodies for lists it. Its peer's next fallback header ends
// its window; a header above the fallback that lists it renews nothing.
func TestBodyListedOnlyByUnexpectedHeaderIsNotRenewed(t *testing.T) {
	chain, _, _ := withBodyFetch(t)
	now := withSweepClocks(t)
	a, b := [4]byte{203, 0, 113, 93}, [4]byte{203, 0, 113, 94}
	for _, p := range [][4]byte{a, b} {
		forgetHeaderRequests(p)
		p := p
		t.Cleanup(func() { forgetHeaderRequests(p) })
	}
	x := n01Body(t, 0xD1)
	first := signedForkBlockWithTxs(t, 61, chain[60], []common.Hash{x.Hash})
	recordHeaderRequest(a, 60, 70)
	OnMessage(a, shMessage(heightsFrom(60, 2), []blocks.Block{chain[60], first}))
	transactionServices.OnMessage(bodyServer, n01Bx(x))
	if !transactionsDefinition.CheckFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], x.Hash.GetBytes()) {
		t.Fatal("the fallback header's body was not stored")
	}

	*now = now.Add(time.Minute)
	next := signedForkBlockWithTxs(t, 61, chain[60], bogusHashes(1, 0xD2))
	recordHeaderRequest(a, 60, 70)
	OnMessage(a, shMessage(heightsFrom(60, 2), []blocks.Block{chain[60], next}))
	other := signedForkBlockWithTxs(t, 61, chain[60], bogusHashes(1, 0xD3))
	above := signedForkBlockWithTxs(t, 62, other, []common.Hash{x.Hash})
	recordHeaderRequest(b, 60, 70)
	OnMessage(b, shMessage(heightsFrom(60, 3), []blocks.Block{chain[60], other, above}))

	*now = now.Add(time.Second)
	sweepBodiesPeriodically(*now)
	if transactionsDefinition.CheckFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], x.Hash.GetBytes()) {
		t.Fatal("a body no expected header lists outlived its replaced fallback slot")
	}
}

// Fix round 2, item 1 (N1): the run's bookkeeping is judged on the run set
// alone. A full batch whose bodies came in, its hashes then listed by
// signed-only h+1 headers in many slots, still makes room for the next
// batch's hashes.
func TestRunPruneIgnoresFallbackSlots(t *testing.T) {
	withFreshMissingTx(t)
	transactionServices.ClearExpectedTxBodies()
	t.Cleanup(transactionServices.ClearExpectedTxBodies)
	limit := common.MaxBatchBodies()
	per := int(common.MaxTransactionsPerBlock)
	first := make([][]byte, 0, limit)
	for i := 0; i < limit; i++ {
		b := make([]byte, common.HashLength)
		b[0], b[1], b[2], b[3] = 0xCE, byte(i>>16), byte(i>>8), byte(i)
		first = append(first, b)
	}
	now := time.Now()
	if due, _, _ := dueMissingTxRequests(first, now); len(due) != limit {
		t.Fatalf("fixture: %d of %d due", len(due), limit)
	}
	for _, h := range first {
		transactionServices.TakeExpectedForTest(h) // its body came in
	}
	for p := 0; p*per < limit; p++ {
		slot := make([]common.Hash, 0, per)
		for _, h := range first[p*per : (p+1)*per] {
			slot = append(slot, common.GetHashFromBytes(h))
		}
		transactionServices.ExpectFallbackBodies([4]byte{198, 18, 1, byte(p)}, slot[0], transactionServices.FallbackTip{Height: 60}, slot)
	}
	next := txHash(0x78)
	if due, _, _ := dueMissingTxRequests([][]byte{next}, now); len(due) != 1 {
		t.Fatal("fallback slots listing a delivered batch kept the run's bookkeeping full")
	}
}

// Fix round 2, item 1: an applied block's entries leave the bookkeeping at
// once, even while later blocks of its batch still wait for bodies.
func TestAppliedBlockDropsItsMissingEntries(t *testing.T) {
	chain, k, _ := withBodyFetch(t)
	withAppliedFunds(t)
	a, b := n01Body(t, 0xE5), n01Body(t, 0xE6)
	b61 := h2BlockWithTxs(t, k, chain[60], 0, []common.Hash{a.Hash})
	b62 := h2BlockWithTxs(t, k, b61, 0, []common.Hash{b.Hash})
	batch := []blocks.Block{chain[60], b61, b62}
	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, shMessage(heightsFrom(60, 3), batch))
	pendingMissing(t, 2, "first round")
	transactionServices.OnMessage(bodyServer, n01Bx(a))
	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, shMessage(heightsFrom(60, 3), batch))
	if h := common.GetHeight(); h != 61 {
		t.Fatalf("height %d, want 61", h)
	}
	pendingMissing(t, 1, "after block 61 applied")
}

// Fix round 2, item 4: a fallback header whose bodies are all present is
// not cut for want of a slot for its sender.
func TestCompleteFallbackHeaderAppliesWithoutASlot(t *testing.T) {
	chain, k, _ := withBodyFetch(t)
	withAppliedFunds(t)
	withIneligibleSnapshotAt60(t)
	restore := transactionServices.SetSyncPeerConnectedForTest(func([4]byte) bool { return false })
	t.Cleanup(func() { restore() })
	a := n01Body(t, 0xE7)
	if err := a.StoreToDBPoolTx(common.TransactionPoolHashesDBPrefix[:]); err != nil {
		t.Fatal(err)
	}
	b61 := h2BlockWithTxs(t, k, chain[60], 0, []common.Hash{a.Hash})
	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, shMessage(heightsFrom(60, 2), []blocks.Block{chain[60], b61}))
	if h := common.GetHeight(); h != 61 {
		t.Fatalf("height %d: a complete fallback header was cut for want of a slot", h)
	}
}

// Fix round 3 (a), sync level: catch-up one block at a time under a stale
// snapshot - each next h+1 is a different header from the same source, and
// our tip has just advanced, so it takes the slot at once.
func TestFallbackCatchUpIsNeverDelayed(t *testing.T) {
	chain, k, _ := withBodyFetch(t)
	withAppliedFunds(t)
	withIneligibleSnapshotAt60(t)
	account.StakingRWMutex.Lock()
	saved := account.StakingAccounts
	for i := 0; i < 256; i++ {
		account.StakingAccounts[i] = account.StakingAccountsType{AllStakingAccounts: map[[common.AddressLength]byte]account.StakingAccount{}}
	}
	account.StakingRWMutex.Unlock()
	t.Cleanup(func() {
		account.StakingRWMutex.Lock()
		account.StakingAccounts = saved
		account.StakingRWMutex.Unlock()
	})
	a, b := n01Body(t, 0xE8), n01Body(t, 0xE9)
	b61 := h2BlockWithTxs(t, k, chain[60], 0, []common.Hash{a.Hash})
	b62 := h2BlockWithTxs(t, k, b61, 0, []common.Hash{b.Hash})
	batch := []blocks.Block{chain[60], b61, b62}
	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, shMessage(heightsFrom(60, 3), batch))
	transactionServices.OnMessage(bodyServer, n01Bx(a))
	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, shMessage(heightsFrom(60, 3), batch)) // applies 61
	if h := common.GetHeight(); h != 61 {
		t.Fatalf("height %d, want 61", h)
	}
	recordHeaderRequest(requestedPeer, 61, 70)
	OnMessage(requestedPeer, shMessage(heightsFrom(61, 2), batch[1:]))
	if !transactionServices.BodyExpected(b.Hash.GetBytes()) {
		t.Fatal("the next h+1 after our tip advanced was not requested at once")
	}
}

// Fix round 4 (M1): a peer's never-answered fallback request throttles
// header requests to THAT peer only, and leaves with its slot's header.
func TestFallbackRequestThrottlesOnlyItsOwnPeer(t *testing.T) {
	withFreshMissingTx(t)
	transactionServices.ClearExpectedTxBodies()
	t.Cleanup(transactionServices.ClearExpectedTxBodies)
	x, y := [4]byte{198, 18, 9, 1}, [4]byte{198, 18, 9, 2}
	hs := bogusHashes(2, 0xC1)
	header := hs[0]
	tip := transactionServices.FallbackTip{Height: 60}
	if !transactionServices.ExpectFallbackBodies(x, header, tip, hs) {
		t.Fatal("slot refused")
	}
	missing := [][]byte{hs[0].GetBytes(), hs[1].GetBytes()}
	if due, _, _ := dueFallbackRequests(tcpip.RefOf(x), header, missing, time.Now()); len(due) != 2 {
		t.Fatalf("%d due, want 2", len(due))
	}
	if n := outstandingMissingTxCount(); n != 0 {
		t.Fatalf("the run count includes fallback requests: %d", n)
	}
	lastHeaderRequestMutex.Lock()
	lastHeaderRequest[x] = headerRequestMark{at: time.Now().Add(-2 * headerRequestMinInterval)}
	lastHeaderRequest[y] = headerRequestMark{at: time.Now().Add(-2 * headerRequestMinInterval)}
	lastHeaderRequestMutex.Unlock()
	t.Cleanup(func() {
		lastHeaderRequestMutex.Lock()
		delete(lastHeaderRequest, x)
		delete(lastHeaderRequest, y)
		lastHeaderRequestMutex.Unlock()
	})
	if _, ok := allowHeaderRequest(y); !ok {
		t.Fatal("another peer's fallback request throttled our header request to y")
	}
	if _, ok := allowHeaderRequest(x); ok {
		t.Fatal("x's own outstanding fallback request did not throttle requests to x")
	}
	// The slot takes the next header (our tip moved): x's request is gone.
	next := bogusHashes(1, 0xC2)
	if !transactionServices.ExpectFallbackBodies(x, next[0], transactionServices.FallbackTip{Height: 61}, next) {
		t.Fatal("next header refused")
	}
	if fallbackRequestPending(x) {
		t.Fatal("x's fallback request outlived its slot's header")
	}
}

// Fix round 4 (M1): applying the fallback header's block clears its request.
func TestAppliedFallbackBlockClearsItsRequest(t *testing.T) {
	withFreshMissingTx(t)
	missingTxMutex.Lock()
	fallbackMissing[[4]byte{198, 18, 9, 3}] = fallbackRequest{header: bogusHashes(1, 0xC3)[0], missing: 1, lastRequest: time.Now()}
	missingTxMutex.Unlock()
	dropFallbackRequestsFor(bogusHashes(1, 0xC3)[0])
	missingTxMutex.Lock()
	n := len(fallbackMissing)
	missingTxMutex.Unlock()
	if n != 0 {
		t.Fatal("the applied block's fallback request stayed")
	}
}
