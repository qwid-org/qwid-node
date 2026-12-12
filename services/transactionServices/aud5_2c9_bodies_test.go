package transactionServices

import (
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Stage 2C task 9: every solicited bx body - verified, failed, or not
// verifiable here (sender's key unknown) - is released to the D0 sweep for
// the expectation window. Only the failed ones used to be: a verified or a
// keyless body for a block that never applied stayed in D0 for good.

// withBodyClocks pins the expectation clock and the sweep clock to one
// movable time.
func withBodyClocks(t *testing.T) *time.Time {
	t.Helper()
	now := time.Now()
	restore := SetBodyClockForTest(func() time.Time { return now })
	savedSweep := transactionsPool.SweepNow
	transactionsPool.SweepNow = func() time.Time { return now }
	t.Cleanup(func() {
		restore()
		transactionsPool.SweepNow = savedSweep
		ClearExpectedTxBodies()
	})
	return &now
}

func deliverSolicited(t *testing.T, tx transactionsDefinition.Transaction) {
	t.Helper()
	ExpectTxBodies([][]byte{tx.Hash.GetBytes()})
	OnMessage([4]byte{198, 51, 100, 21}, bxMessage(tx))
	if !inD0(tx.Hash.GetBytes()) {
		t.Fatal("the requested body was not stored")
	}
}

func TestSolicitedBodiesAreSweptAfterTheWindow(t *testing.T) {
	k := admitSender(t, 1_000_000_000_000)
	common.IsSyncing.Store(false)
	now := withBodyClocks(t)
	keyless := keylessTx(t, 0x91)                                      // sender key unknown: not verified
	verified := k.signed(t, pricedTransfer(k, 1, 91))                  // verifies on the current state
	failed := corrupted(k.signed(t, pricedTransfer(k, 1, 92)), k.addr) // fails on the current state
	for _, tx := range []transactionsDefinition.Transaction{keyless, verified, failed} {
		deliverSolicited(t, tx)
	}
	*now = now.Add(expectedBodyForget - time.Second)
	transactionsPool.PoolsTx.SweepReleasedBodies()
	for _, tx := range []transactionsDefinition.Transaction{keyless, verified, failed} {
		if !inD0(tx.Hash.GetBytes()) {
			t.Fatalf("body %x swept inside its window", tx.Hash.GetBytes()[:4])
		}
	}
	*now = now.Add(2 * time.Second)
	transactionsPool.PoolsTx.SweepReleasedBodies()
	for name, tx := range map[string]transactionsDefinition.Transaction{"keyless": keyless, "verified": verified, "failed": failed} {
		if inD0(tx.Hash.GetBytes()) {
			t.Errorf("the %s solicited body of a block that never applied outlived the window", name)
		}
	}
}

// A body whose hash is asked for again keeps its place for a new window; one
// that is not is swept when its first window ends.
func TestRenewedSolicitedBodySurvivesItsFirstWindow(t *testing.T) {
	k := admitSender(t, 1_000_000_000_000)
	common.IsSyncing.Store(false)
	now := withBodyClocks(t)
	renewed := corrupted(k.signed(t, pricedTransfer(k, 1, 93)), k.addr)
	lapsed := corrupted(k.signed(t, pricedTransfer(k, 1, 94)), k.addr)
	deliverSolicited(t, renewed)
	deliverSolicited(t, lapsed)
	*now = now.Add(8 * time.Minute)
	RenewSolicitedBodies([]common.Hash{renewed.Hash})
	*now = now.Add(3 * time.Minute)
	transactionsPool.PoolsTx.SweepReleasedBodies()
	if inD0(lapsed.Hash.GetBytes()) {
		t.Error("a solicited body nobody asked for again outlived its window")
	}
	if !inD0(renewed.Hash.GetBytes()) {
		t.Fatal("a renewed solicited body was swept inside its renewed window")
	}
	*now = now.Add(expectedBodyForget)
	transactionsPool.PoolsTx.SweepReleasedBodies()
	if inD0(renewed.Hash.GetBytes()) {
		t.Error("a renewed solicited body outlived its renewed window")
	}
}

// A solicited body that gossip then offers to a full pool, which evicts it
// at once, is still swept: the self-eviction no longer withdraws its release.
func TestSelfEvictedSolicitedBodyIsStillSwept(t *testing.T) {
	k := admitSender(t, 1_000_000_000_000)
	common.IsSyncing.Store(false)
	now := withBodyClocks(t)
	fillPool(t, 2, 2, 5)
	saved := poolAdmitsPriority
	poolAdmitsPriority = func(int64) bool { return true }
	t.Cleanup(func() { poolAdmitsPriority = saved })
	tx := k.signed(t, pricedTransfer(k, 1, 95))
	deliverSolicited(t, tx)
	if got := admitToPool(tx, nil); got != refusedPoolFull {
		t.Fatalf("a self-evicted candidate was answered %v", got)
	}
	*now = now.Add(expectedBodyForget + time.Second)
	transactionsPool.PoolsTx.SweepReleasedBodies()
	if inD0(tx.Hash.GetBytes()) {
		t.Fatal("a solicited body the pool evicted at once was never swept")
	}
}

// The expected set holds at most one batch of full blocks; further hashes
// are refused, never by evicting the ones in flight.
func TestExpectedBodiesAreCapped(t *testing.T) {
	ClearExpectedTxBodies()
	t.Cleanup(ClearExpectedTxBodies)
	limit := common.MaxBatchBodies()
	hashes := make([][]byte, 0, limit+1)
	for i := 0; i <= limit; i++ {
		b := make([]byte, common.HashLength)
		b[0], b[1], b[2], b[3] = 0xCA, byte(i>>16), byte(i>>8), byte(i)
		hashes = append(hashes, b)
	}
	if got := len(ExpectTxBodies(hashes[:limit])); got != limit {
		t.Fatalf("accepted %d expectations of %d below the cap", got, limit)
	}
	if got := ExpectTxBodies(hashes[limit:]); len(got) != 0 {
		t.Fatal("the expected set took a hash past its cap")
	}
	if takeExpected(hashes[limit]) {
		t.Fatal("a refused expectation is expected")
	}
	if !takeExpected(hashes[0]) {
		t.Fatal("an expectation in flight was evicted")
	}
	// Room again: a new hash is taken; one already expected is renewed.
	if got := ExpectTxBodies(hashes[limit:]); len(got) != 1 {
		t.Fatal("a freed place was not reused")
	}
	if got := ExpectTxBodies(hashes[1:2]); len(got) != 1 {
		t.Fatal("re-expecting a hash in a full set was refused")
	}
}

// st answers serve pooled and confirmed bodies only, never BadTransactionDB.
func TestStDoesNotServeBadTransactions(t *testing.T) {
	withBxTestDB(t)
	tx := keylessTx(t, 0x92)
	if err := tx.StoreToDBPoolTx(common.BadTransactionDBPrefix[:]); err != nil {
		t.Fatal(err)
	}
	if _, ok := loadForSt(tx.Hash.GetBytes()); ok {
		t.Fatal("st served a body from the bad-transaction DB")
	}
	if err := tx.StoreToDBPoolTx(common.TransactionDBPrefix[:]); err != nil {
		t.Fatal(err)
	}
	if _, ok := loadForSt(tx.Hash.GetBytes()); !ok {
		t.Fatal("st did not serve a confirmed body")
	}
}

// Fix round 1, item 1: the bodies of a header that passed only the
// signature-and-link check (the h+1 fallback) are expected per connected
// peer, one header at a time, apart from the capped verified-run set.

func fallbackHashes(tag byte, n int) []common.Hash {
	out := make([]common.Hash, 0, n)
	for i := 0; i < n; i++ {
		var b [common.HashLength]byte
		b[0], b[1], b[2], b[3] = 0xFB, tag, byte(i>>8), byte(i)
		out = append(out, common.Hash(b))
	}
	return out
}

func withConnectedPeers(t *testing.T, connected map[[4]byte]bool) {
	t.Helper()
	restore := SetSyncPeerConnectedForTest(func(a [4]byte) bool { return connected[a] })
	ClearExpectedTxBodies()
	t.Cleanup(func() { restore(); ClearExpectedTxBodies() })
}

func TestFallbackSlotIsReplacedByThePeersNextHeader(t *testing.T) {
	a, b := [4]byte{10, 0, 0, 1}, [4]byte{10, 0, 0, 2}
	withConnectedPeers(t, map[[4]byte]bool{a: true, b: true})
	first, second := fallbackHashes(1, 3), fallbackHashes(2, 3)
	shared := first[0]
	if !expectSlot(a, first) || !expectSlot(b, []common.Hash{shared}) {
		t.Fatal("a connected peer's fallback header was refused")
	}
	if !expectSlot(a, second) {
		t.Fatal("the peer's next fallback header was refused")
	}
	if BodyExpected(first[1].GetBytes()) {
		t.Error("a replaced fallback header's hash is still expected")
	}
	if !BodyExpected(shared.GetBytes()) {
		t.Error("a hash another peer's slot expects was dropped with the replaced slot")
	}
	if !BodyExpected(second[2].GetBytes()) {
		t.Error("the new fallback header's hash is not expected")
	}
}

func TestDisconnectedPeerFallbackSlotIsFreed(t *testing.T) {
	a := [4]byte{10, 0, 0, 3}
	connected := map[[4]byte]bool{a: true}
	withConnectedPeers(t, connected)
	hs := fallbackHashes(3, 2)
	expectSlot(a, hs)
	connected[a] = false
	if BodyExpected(hs[0].GetBytes()) {
		t.Fatal("a disconnected peer's fallback hash is still expected")
	}
	if n := fallbackSlotCount(); n != 0 {
		t.Fatalf("%d fallback slot(s) left after the peer disconnected", n)
	}
	if expectSlot([4]byte{10, 0, 0, 4}, hs) {
		t.Fatal("a slot was opened for a peer that is not connected")
	}
}

// Fallback slots never take places of the verified-run set.
func TestFallbackSlotsDoNotFillTheRunSet(t *testing.T) {
	connected := map[[4]byte]bool{}
	for i := 0; i < 30; i++ {
		connected[[4]byte{10, 1, 0, byte(i)}] = true
	}
	withConnectedPeers(t, connected)
	for p := range connected {
		expectSlot(p, fallbackHashes(p[3], int(common.MaxTransactionsPerBlock)))
	}
	limit := common.MaxBatchBodies()
	hashes := make([][]byte, 0, limit)
	for i := 0; i < limit; i++ {
		b := make([]byte, common.HashLength)
		b[0], b[1], b[2], b[3] = 0xCD, byte(i>>16), byte(i>>8), byte(i)
		hashes = append(hashes, b)
	}
	if got := len(ExpectTxBodies(hashes)); got != limit {
		t.Fatalf("the run set took %d of %d hashes beside full fallback slots", got, limit)
	}
}

// A replaced slot's stored bodies leave at the next sweep.
func TestReplacedFallbackSlotBodiesAreSwept(t *testing.T) {
	withBxTestDB(t)
	a := [4]byte{10, 0, 0, 5}
	withConnectedPeers(t, map[[4]byte]bool{a: true})
	now := withBodyClocks(t)
	common.IsSyncing.Store(false)
	body := keylessTx(t, 0x93)
	expectSlot(a, []common.Hash{body.Hash})
	OnMessage([4]byte{198, 51, 100, 22}, bxMessage(body))
	if !inD0(body.Hash.GetBytes()) {
		t.Fatal("a body of a fallback header was not stored")
	}
	expectSlot(a, fallbackHashes(5, 1))
	*now = now.Add(time.Second)
	transactionsPool.PoolsTx.SweepReleasedBodies()
	if inD0(body.Hash.GetBytes()) {
		t.Fatal("the body of a replaced fallback header outlived the replacement")
	}
}

// Fix round 2, item 3: a fallback slot belongs to a source IP address - all
// node ids and connections behind one IP share it.
func TestFallbackSlotIsPerSourceIP(t *testing.T) {
	ip := [4]byte{198, 18, 7, 7}
	restore := SetSyncPeerConnectedForTest(func(a [4]byte) bool { return a == ip })
	ClearExpectedTxBodies()
	t.Cleanup(func() { restore(); ClearExpectedTxBodies() })
	var idA, idB common.Address
	idA.ByteValue[0], idA.ByteValue[1] = 0x5A, 0x01
	idB.ByteValue[0], idB.ByteValue[1] = 0x5A, 0x02
	hA, hB := tcpip.HandleForPeer(idA, ip), tcpip.HandleForPeer(idB, ip)
	if hA == hB {
		t.Fatal("fixture: two node ids share a handle")
	}
	first, second := fallbackHashes(0x31, 2), fallbackHashes(0x32, 2)
	if !expectSlot(hA, first) || !expectSlot(hB, second) {
		t.Fatal("a connected source's fallback header was refused")
	}
	if BodyExpected(first[0].GetBytes()) {
		t.Error("a second node id behind the same IP got a slot of its own")
	}
	if n := fallbackSlotCount(); n != 1 {
		t.Fatalf("%d fallback slots for one source IP, want 1", n)
	}
}

// Fix round 2, item 2: replacing a slot ends only the windows of bodies
// first stored through that slot - never a body the verified run stored or
// took over, nor one a live block asked for.
func TestReplacedSlotSparesRunAndLiveBodies(t *testing.T) {
	// The live-requested body verifies here: a provisional one (AUD5-3A-7)
	// is absent to a live request, which takes over only a verified copy.
	k := admitSender(t, 1_000_000_000_000)
	a := [4]byte{10, 0, 0, 6}
	withConnectedPeers(t, map[[4]byte]bool{a: true})
	withSendChan(t)
	now := withBodyClocks(t)
	common.IsSyncing.Store(false)
	runBody, takenOver, live, slotOnly := keylessTx(t, 0x94), keylessTx(t, 0x95), k.signed(t, pricedTransfer(k, 1, 96)), keylessTx(t, 0x97)
	all := []common.Hash{runBody.Hash, takenOver.Hash, live.Hash, slotOnly.Hash}
	ExpectTxBodies([][]byte{runBody.Hash.GetBytes()})
	expectSlot(a, all)
	OnMessage([4]byte{198, 51, 100, 23}, bxMessage(runBody, takenOver, live, slotOnly))
	for _, tx := range []transactionsDefinition.Transaction{runBody, takenOver, live, slotOnly} {
		if !inD0(tx.Hash.GetBytes()) {
			t.Fatal("fixture: a body was not stored")
		}
	}
	RenewRunBodies([]common.Hash{takenOver.Hash}) // a verified run lists it now
	expectLiveBodies([][]byte{live.Hash.GetBytes()})
	if got := admitSolicited(live); got != alreadyKnown {
		t.Fatalf("a live request for a stored body was answered %v", got)
	}

	expectSlot(a, fallbackHashes(0x33, 1))
	*now = now.Add(time.Second)
	transactionsPool.PoolsTx.SweepReleasedBodies()
	if inD0(slotOnly.Hash.GetBytes()) {
		t.Error("a body only the replaced slot held outlived the replacement")
	}
	for name, tx := range map[string]transactionsDefinition.Transaction{"run-stored": runBody, "run-taken-over": takenOver, "live-requested": live} {
		if !inD0(tx.Hash.GetBytes()) {
			t.Errorf("replacing a slot ended the window of a %s body", name)
		}
	}
}

// expectSlot registers a fallback header listing hashes, each call on a new
// tip of ours, so a replacement is never held back by the 15 s rule.
var slotTestTip int64 = 1000

func slotHeader(hashes []common.Hash) common.Hash {
	var h common.Hash
	if len(hashes) > 0 {
		h = hashes[0]
	}
	h[31] ^= 0xA5
	h[30] = byte(len(hashes))
	return h
}

func expectSlot(peer [4]byte, hashes []common.Hash) bool {
	slotTestTip++
	return ExpectFallbackBodies(peer, slotHeader(hashes), tipAt(slotTestTip), 1, hashes)
}

// Fix round 3: on an unchanged tip, a source's slot takes a DIFFERENT header
// at most once per fallbackReplaceInterval; the current expectations stay.
func TestEarlyDifferentFallbackHeaderIsIgnored(t *testing.T) {
	a := [4]byte{10, 0, 0, 7}
	withConnectedPeers(t, map[[4]byte]bool{a: true})
	now := withBodyClocks(t)
	first, second := fallbackHashes(0x41, 2), fallbackHashes(0x42, 2)
	if !ExpectFallbackBodies(a, slotHeader(first), tipAt(60), 1, first) {
		t.Fatal("an empty slot refused its first header")
	}
	*now = now.Add(5 * time.Second)
	if !ExpectFallbackBodies(a, slotHeader(first), tipAt(60), 1, first) {
		t.Fatal("the same header re-sent was refused")
	}
	if ExpectFallbackBodies(a, slotHeader(second), tipAt(60), 1, second) {
		t.Fatal("a different header replaced the slot within the interval on an unchanged tip")
	}
	if !BodyExpected(first[0].GetBytes()) || BodyExpected(second[0].GetBytes()) {
		t.Fatal("an ignored header changed the slot's expectations")
	}
	*now = now.Add(fallbackReplaceInterval)
	if !ExpectFallbackBodies(a, slotHeader(second), tipAt(60), 1, second) {
		t.Fatal("a different header was refused after the interval")
	}
	if BodyExpected(first[0].GetBytes()) || !BodyExpected(second[0].GetBytes()) {
		t.Fatal("the replacement after the interval did not take the slot")
	}
}

// Fix round 3 (a): a new tip of ours lets the next h+1 replace the slot at
// once - honest one-block-at-a-time catch-up is never delayed.
func TestTipChangeReplacesFallbackSlotAtOnce(t *testing.T) {
	a := [4]byte{10, 0, 0, 8}
	withConnectedPeers(t, map[[4]byte]bool{a: true})
	withBodyClocks(t) // time stands still
	h61, h62 := fallbackHashes(0x43, 1), fallbackHashes(0x44, 1)
	ExpectFallbackBodies(a, slotHeader(h61), tipAt(60), 1, h61)
	if !ExpectFallbackBodies(a, slotHeader(h62), tipAt(61), 1, h62) {
		t.Fatal("the next h+1 after our tip advanced was held back")
	}
}

func keylessTxN(t *testing.T, n int) transactionsDefinition.Transaction {
	t.Helper()
	var sender, recipient common.Address
	sender.ByteValue[0], recipient.ByteValue[0], recipient.ByteValue[1] = 0xAD, byte(n>>8), byte(n)
	sig, err := common.GetSignatureFromBytes(make([]byte, common.SignatureLength()), sender)
	if err != nil {
		t.Fatal(err)
	}
	tx := transactionsDefinition.Transaction{
		TxParam:   transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender, SendingTime: 1, Nonce: int64(n)},
		TxData:    transactionsDefinition.TxData{Recipient: recipient, Amount: 7},
		Signature: sig,
		Height:    5, GasPrice: 1,
	}
	tx.GasUsage = tx.MinGasUsage() // within Verify's bounds, as every listed body is
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	return tx
}

// Fix round 3 (c): one source flooding a distinct header every second on an
// unchanged tip, delivering every body, gets at most one header per
// fallbackReplaceInterval stored - (1 + 60s/15s) headers in a sweep
// interval - and after the sweep only the live header's bodies remain.
func TestFallbackFloodStaysWithinTheBound(t *testing.T) {
	withBxTestDB(t)
	a := [4]byte{10, 0, 0, 9}
	withConnectedPeers(t, map[[4]byte]bool{a: true})
	now := withBodyClocks(t)
	common.IsSyncing.Store(false)
	const perHeader = 10
	var all []transactionsDefinition.Transaction
	n := 0
	for sec := 0; sec <= 60; sec++ {
		bodies := make([]transactionsDefinition.Transaction, 0, perHeader)
		hs := make([]common.Hash, 0, perHeader)
		for i := 0; i < perHeader; i++ {
			tx := keylessTxN(t, n)
			n++
			bodies, hs = append(bodies, tx), append(hs, tx.Hash)
		}
		ExpectFallbackBodies(a, slotHeader(hs), tipAt(60), 1, hs)
		OnMessage([4]byte{198, 51, 100, 24}, bxMessage(bodies...))
		all = append(all, bodies...)
		*now = now.Add(time.Second)
	}
	stored := 0
	for _, tx := range all {
		if inD0(tx.Hash.GetBytes()) {
			stored++
		}
	}
	if limit := perHeader * (1 + int(time.Minute/fallbackReplaceInterval)); stored > limit {
		t.Fatalf("%d bodies stored from one source in a minute, bound %d", stored, limit)
	}
	transactionsPool.PoolsTx.SweepReleasedBodies()
	stored = 0
	for _, tx := range all {
		if inD0(tx.Hash.GetBytes()) {
			stored++
		}
	}
	if stored > perHeader {
		t.Fatalf("%d bodies left after the sweep, want at most the live header's %d", stored, perHeader)
	}
}

// tipAt is a tip of ours at height h, its hash derived from h.
func tipAt(h int64) FallbackTip {
	var b common.Hash
	b[0], b[1], b[2] = 0x7E, byte(h>>8), byte(h)
	return FallbackTip{Height: h, Hash: b}
}

// Fix round 4 (M2): the replacement clock is the source IP's and outlives a
// dropped slot - a reconnect does not let a different header in early.
func TestReconnectDoesNotResetTheReplaceClock(t *testing.T) {
	a := [4]byte{10, 0, 0, 11}
	connected := map[[4]byte]bool{a: true}
	withConnectedPeers(t, connected)
	now := withBodyClocks(t)
	first, second := fallbackHashes(0x51, 2), fallbackHashes(0x52, 2)
	if !ExpectFallbackBodies(a, slotHeader(first), tipAt(60), 1, first) {
		t.Fatal("an empty slot refused its first header")
	}
	connected[a] = false
	if n := fallbackSlotCount(); n != 0 {
		t.Fatalf("%d slots after the source left, want 0", n)
	}
	connected[a] = true
	*now = now.Add(5 * time.Second)
	if ExpectFallbackBodies(a, slotHeader(second), tipAt(60), 1, second) {
		t.Fatal("a reconnect let a different header in within the interval on an unchanged tip")
	}
	*now = now.Add(fallbackReplaceInterval)
	if !ExpectFallbackBodies(a, slotHeader(second), tipAt(60), 1, second) {
		t.Fatal("a different header was refused after the interval")
	}
}

// Fix round 4: the tip is compared by height AND hash - a different block of
// ours at the same height (a fork adopted) is a new tip.
func TestEqualHeightDifferentTipHashReplacesAtOnce(t *testing.T) {
	a := [4]byte{10, 0, 0, 12}
	withConnectedPeers(t, map[[4]byte]bool{a: true})
	withBodyClocks(t)
	first, second := fallbackHashes(0x53, 1), fallbackHashes(0x54, 1)
	ExpectFallbackBodies(a, slotHeader(first), tipAt(60), 1, first)
	other := tipAt(60)
	other.Hash[31] = 0x01
	if !ExpectFallbackBodies(a, slotHeader(second), other, 1, second) {
		t.Fatal("a new tip of ours at the same height did not let the next header in")
	}
	if ExpectFallbackBodies(a, slotHeader(first), other, 1, first) {
		t.Fatal("a different header was taken early on the unchanged (same-hash) tip")
	}
}

// Fix round 4: the per-IP replacement records are bounded - at most
// maxFallbackClocks, and a record leaves fallbackReplaceInterval after its
// header was taken unless the IP still holds a slot.
func TestFallbackReplaceClocksAreBounded(t *testing.T) {
	connected := map[[4]byte]bool{}
	withConnectedPeers(t, connected)
	now := withBodyClocks(t)
	for i := 0; i < maxFallbackClocks(); i++ {
		p := [4]byte{10, 1, byte(i >> 8), byte(i)}
		connected[p] = true
		hs := fallbackHashes(0x55, 1)
		hs[0][5], hs[0][6] = byte(i>>8), byte(i)
		if !ExpectFallbackBodies(p, slotHeader(hs), tipAt(60), 1, hs) {
			t.Fatalf("source %d refused below the cap", i)
		}
		connected[p] = false // leaves: its slot goes, its record stays
	}
	extra := [4]byte{10, 2, 0, 1}
	connected[extra] = true
	hs := fallbackHashes(0x56, 1)
	if ExpectFallbackBodies(extra, slotHeader(hs), tipAt(60), 1, hs) {
		t.Fatal("a source beyond the record cap took a slot")
	}
	if n := fallbackClockCount(); n > maxFallbackClocks() {
		t.Fatalf("%d replacement records, cap %d", n, maxFallbackClocks())
	}
	*now = now.Add(fallbackReplaceInterval)
	if !ExpectFallbackBodies(extra, slotHeader(hs), tipAt(60), 1, hs) {
		t.Fatal("expired records were not pruned")
	}
	if n := fallbackClockCount(); n != 1 {
		t.Fatalf("%d replacement records after the interval, want 1 (the standing slot's)", n)
	}
}

// Stage 2C final fix wave (task 9 a): with the record cap full, a source the
// operator chose (a whitelisted address, a CLI peer, an outbound peer) still
// takes its slot; any other new source is refused.
func TestOperatorChosenSourceBypassesTheRecordCap(t *testing.T) {
	connected := map[[4]byte]bool{}
	withConnectedPeers(t, connected)
	withBodyClocks(t)
	chosen := map[[4]byte]bool{}
	restore := SetOperatorChosenSourceForTest(func(ip [4]byte) bool { return chosen[ip] })
	defer restore()
	for i := 0; i < maxFallbackClocks(); i++ {
		p := [4]byte{10, 3, byte(i >> 8), byte(i)}
		connected[p] = true
		hs := fallbackHashes(0x57, 1)
		hs[0][5], hs[0][6] = byte(i>>8), byte(i)
		if !ExpectFallbackBodies(p, slotHeader(hs), tipAt(60), 1, hs) {
			t.Fatalf("source %d refused below the cap", i)
		}
		connected[p] = false
	}
	stranger, operatorPeer := [4]byte{10, 4, 0, 1}, [4]byte{10, 4, 0, 2}
	connected[stranger], connected[operatorPeer] = true, true
	chosen[operatorPeer] = true
	hs := fallbackHashes(0x58, 1)
	if got := RegisterFallbackBodies(stranger, slotHeader(hs), tipAt(60), 1, hs); got != FallbackRecordsFull {
		t.Fatalf("a new source with the cap full: %v, want FallbackRecordsFull", got)
	}
	if !ExpectFallbackBodies(operatorPeer, slotHeader(hs), tipAt(60), 1, hs) {
		t.Fatal("an operator-chosen source was refused by the record cap")
	}
}

// Task 9 c: the record cap follows common.MaxPeersConnected as genesis sets
// it, read when used.
func TestFallbackRecordCapFollowsMaxPeersConnected(t *testing.T) {
	saved := common.MaxPeersConnected
	defer func() { common.MaxPeersConnected = saved }()
	common.MaxPeersConnected = 11
	if got, want := maxFallbackClocks(), 4*(common.MaxInboundConnectionsPerTopic+11); got != want {
		t.Fatalf("cap %d, want %d", got, want)
	}
}

func TestLiveExpectationsFollowCandidateAndTip(t *testing.T) {
	clearLiveExpected()
	oldHeight := common.GetHeight()
	t.Cleanup(func() { clearLiveExpected(); common.SetHeight(oldHeight) })
	a, b := common.Hash{1}, common.Hash{2}
	TrackLiveCandidate(1, a)
	expectLiveBodies([][]byte{a[:]})
	TrackLiveCandidate(1, b) // the same producer's variant replaces its entry
	expectLiveBodies([][]byte{b[:]})
	if liveExpected(a[:]) || !liveExpected(b[:]) {
		t.Fatal("superseded candidate retained")
	}
	DiscardLiveCandidate(a)
	if !liveExpected(b[:]) {
		t.Fatal("unrelated refusal removed current request")
	}
	common.SetHeight(oldHeight + 1)
	if liveExpected(b[:]) {
		t.Fatal("old height retained")
	}
}

func TestFallbackWindowEndsOnUnchangedHeader(t *testing.T) {
	ip := [4]byte{127, 0, 0, 42}
	withConnectedPeers(t, map[[4]byte]bool{ip: true})
	now := withBodyClocks(t)
	hashes := []common.Hash{{1}}
	head := slotHeader(hashes)
	tip := tipAt(60)
	if !ExpectFallbackBodies(ip, head, tip, 1, hashes) {
		t.Fatal("first request refused")
	}
	*now = now.Add(expectedBodyForget / 2)
	if !ExpectFallbackBodies(ip, head, tip, 1, hashes) {
		t.Fatal("slot lost in its window")
	}
	*now = now.Add(expectedBodyForget/2 + time.Second)
	if BodyExpected(hashes[0][:]) || RegisterFallbackBodies(ip, head, tip, 1, hashes) != FallbackWindowExpired {
		t.Fatal("unchanged header renewed an expired slot")
	}
	if !ExpectFallbackBodies(ip, head, tipAt(61), 1, hashes) {
		t.Fatal("progress did not open a new window")
	}
}

func TestFallbackRetentionAcrossThirtyMinutes(t *testing.T) {
	signer := admitSender(t, 1_000_000_000_000)
	now := withBodyClocks(t)
	connected := map[[4]byte]bool{}
	withConnectedPeers(t, connected)
	var bodies []transactionsDefinition.Transaction
	for i := 1; i <= 4; i++ {
		tx := signer.signed(t, pricedTransfer(signer, 1, int64(i)))
		tx.OutputLogs = make([]byte, 1<<20)
		bodies = append(bodies, tx)
		connected[[4]byte{127, 0, 0, byte(i)}] = true
	}
	for minute := 0; minute <= 30; minute++ {
		for i, tx := range bodies {
			ip := [4]byte{127, 0, 0, byte(i + 1)}
			list := []common.Hash{tx.Hash}
			RegisterFallbackBodies(ip, slotHeader(list), tipAt(60), 1, list)
			OnMessage(ip, bxMessage(tx))
		}
		transactionsPool.PoolsTx.SweepReleasedBodies()
		for _, tx := range bodies {
			stored, err := transactionsDefinition.LoadFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], tx.Hash[:])
			if minute < 10 {
				if err != nil || len(stored.OutputLogs) != 0 {
					t.Fatalf("minute %d: stored body or log retention: %v", minute, err)
				}
			} else if inD0(tx.Hash[:]) {
				t.Fatalf("minute %d: expired body retained", minute)
			}
		}
		*now = now.Add(time.Minute)
	}
}
