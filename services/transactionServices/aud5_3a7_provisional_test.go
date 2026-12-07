package transactionServices

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// AUD5-3A-7 (design section 6, CRYPTOIMPL-03): a requested bx body that
// fails Verify on this node's state is PROVISIONAL - stored, never served,
// never pooled, replaced by a copy that verifies. Its supplier is charged
// only for a body bad by itself (intrinsicVerifyFailure, ruling R7).

var provisionalPeer = [4]byte{198, 51, 100, 47}

// badCopy is tx with its signature corrupted: the same hash (the signature
// is outside it), a body that does not verify under the sender's key.
func badCopy(tx transactionsDefinition.Transaction) transactionsDefinition.Transaction {
	return corrupted(tx, tx.TxParam.Sender)
}

// deliverExpected expects the hashes and hands the bodies to the bx
// handler as one frame of provisionalPeer.
func deliverExpected(t *testing.T, txs ...transactionsDefinition.Transaction) {
	t.Helper()
	hashes := make([][]byte, 0, len(txs))
	for _, tx := range txs {
		hashes = append(hashes, tx.Hash.GetBytes())
	}
	ExpectTxBodies(hashes)
	OnMessage(provisionalPeer, bxMessage(txs...))
}

// TestHonestRelayNotChargedForUnjudgeableBody (Review Focus 5): a body this
// node cannot judge - a sender key it does not know, or a signature failing
// under a key registered too recently to judge (penaltyKeySettleBlocks) - is
// stored provisional and charges nobody; a body under a hash it does not
// produce is not stored and charges its frame's sender once.
func TestHonestRelayNotChargedForUnjudgeableBody(t *testing.T) {
	c, charges := wiredPool(t)
	t.Cleanup(ClearExpectedTxBodies)
	keyless := keylessTx(t, 0x47)
	bad := badCopy(transfer(t, c, 47))
	deliverExpected(t, keyless, bad)
	for name, tx := range map[string]transactionsDefinition.Transaction{"unknown key": keyless, "unsettled key": bad} {
		h := tx.Hash.GetBytes()
		if !storedInD0(tx) || !transactionsPool.PoolsTx.IsProvisional(h) {
			t.Fatalf("%s: stored %v, provisional %v - want a provisional body", name, storedInD0(tx), transactionsPool.PoolsTx.IsProvisional(h))
		}
		if transactionsPool.PoolsTx.TransactionExists(h) {
			t.Fatalf("%s: a provisional body entered the pool", name)
		}
	}
	if *charges != 0 {
		t.Fatalf("bodies this node could not judge charged their relay %d time(s)", *charges)
	}

	// Two bodies under hashes they do not produce, in one frame.
	g1, g2 := transfer(t, c, 48), transfer(t, c, 49)
	m1, m2 := transfer(t, c, 50), transfer(t, c, 51)
	m1.Hash, m2.Hash = g1.Hash, g2.Hash
	deliverExpected(t, m1, m2)
	if storedInD0(g1) || storedInD0(g2) {
		t.Fatal("a body was stored under a hash it does not produce")
	}
	if *charges != 1 {
		t.Fatalf("a frame of bodies bad by themselves charged its sender %d time(s), want once", *charges)
	}
	if !BodyExpected(g1.Hash.GetBytes()) || !BodyExpected(g2.Hash.GetBytes()) {
		t.Fatal("a bad answer used up the expectation of the genuine body")
	}
}

// noPossessionProof is X's vouched registration of a fresh key without the
// key's proof of possession: bad by its bytes alone (badKeyPossession).
func noPossessionProof(t *testing.T, c *wiredchain.Chain, n int64) transactionsDefinition.Transaction {
	t.Helper()
	k := m1NewKey(t)
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: c.X.Addr, SendingTime: 1, Nonce: n},
		TxData:  transactionsDefinition.TxData{Recipient: common.KeyRegisterAddress, Pubkey: k.enclosed(t, c.X.Addr)},
		Height:  c.Tip.GetHeader().Height, GasPrice: 1, GasUsage: 1_000_000,
	}
	if est := tx.GasUsageEstimate(); est > tx.GasUsage {
		tx.GasUsage = est
	}
	c.X.SignTx(t, &tx)
	return tx
}

// An expected body bad by itself AFTER the expectation is taken - a key
// registration without its proof of possession - is not stored, its
// expectation is put back, and the frame's sender is charged once however
// many such bodies the frame carries. A signature failing under the
// sender's SETTLED key is not bad by itself on the sync path: the block's
// parent may hold another key (design section 6) - provisional, no charge.
func TestIntrinsicBodyRearmsItsExpectation(t *testing.T) {
	c, charges := wiredPool(t)
	settledHeight(t)
	t.Cleanup(ClearExpectedTxBodies)
	p1, p2 := noPossessionProof(t, c, 52), noPossessionProof(t, c, 59)
	deliverExpected(t, p1, p2)
	for _, tx := range []transactionsDefinition.Transaction{p1, p2} {
		if storedInD0(tx) || transactionsPool.PoolsTx.IsProvisional(tx.Hash.GetBytes()) {
			t.Fatal("a key registration without its proof of possession was stored")
		}
		if !BodyExpected(tx.Hash.GetBytes()) {
			t.Fatal("the expectation was not put back")
		}
	}
	if *charges != 1 {
		t.Fatalf("a frame of bodies bad by themselves charged %d time(s), want 1", *charges)
	}

	genuine := transfer(t, c, 60)
	deliverExpected(t, badCopy(genuine))
	if !storedInD0(genuine) || !transactionsPool.PoolsTx.IsProvisional(genuine.Hash.GetBytes()) {
		t.Fatal("a body failing under the sender's settled key was not stored provisional")
	}
	if *charges != 1 {
		t.Fatal("a signature failing under a settled key charged the sync relay")
	}
	OnMessage(provisionalPeer, bxMessage(genuine))
	if transactionsPool.PoolsTx.IsProvisional(genuine.Hash.GetBytes()) || !bytes.Equal(d0Bytes(t, genuine.Hash.GetBytes()), genuine.GetBytes()) {
		t.Fatal("the genuine body did not replace the provisional one")
	}
	if *charges != 1 {
		t.Fatal("the genuine answer was charged")
	}
}

// R6: a full provisional set stores nothing and puts the expectation back.
func TestProvisionalSetFullStoresNothing(t *testing.T) {
	c, charges := wiredPool(t)
	t.Cleanup(ClearExpectedTxBodies)
	for i := 0; i < maxProvisionalBodies(); i++ {
		b := make([]byte, common.HashLength)
		b[0], b[1], b[2], b[3] = 0xFE, byte(i>>16), byte(i>>8), byte(i)
		if !transactionsPool.PoolsTx.MarkProvisional(b, maxProvisionalBodies()) {
			t.Fatalf("mark %d refused below the bound", i)
		}
	}
	bad := badCopy(transfer(t, c, 53))
	deliverExpected(t, bad)
	if storedInD0(bad) || transactionsPool.PoolsTx.IsProvisional(bad.Hash.GetBytes()) {
		t.Fatal("a provisional body was stored past the bound")
	}
	if !BodyExpected(bad.Hash.GetBytes()) {
		t.Fatal("the expectation of a body refused for the bound was not put back")
	}
	if *charges != 0 {
		t.Fatal("a full provisional set charged the relay")
	}
}

// The bound is one batch of full blocks plus one header per fallback slot.
func TestMaxProvisionalBodies(t *testing.T) {
	want := common.MaxBatchBodies() + maxFallbackClocks()*int(common.MaxTransactionsPerBlock)
	if got := maxProvisionalBodies(); got != want || got <= common.MaxBatchBodies() {
		t.Fatalf("maxProvisionalBodies() = %d, want %d", got, want)
	}
}

// TestVerifyingCopyReplacesProvisional: the genuine copy arriving after a
// bad-signature one - unrequested now, the expectation was taken - replaces
// it and ends its provisional state; a second bad copy is ignored.
func TestVerifyingCopyReplacesProvisional(t *testing.T) {
	c, charges := wiredPool(t)
	t.Cleanup(ClearExpectedTxBodies)
	genuine := transfer(t, c, 54)
	bad := badCopy(genuine)
	deliverExpected(t, bad)
	h := genuine.Hash.GetBytes()
	if !transactionsPool.PoolsTx.IsProvisional(h) {
		t.Fatal("the bad-signature body is not provisional")
	}
	OnMessage(provisionalPeer, bxMessage(genuine))
	if transactionsPool.PoolsTx.IsProvisional(h) {
		t.Fatal("a verifying copy did not end the provisional state")
	}
	if got := d0Bytes(t, h); !bytes.Equal(got, genuine.GetBytes()) {
		t.Fatal("D0 does not hold the verifying copy")
	}
	OnMessage(provisionalPeer, bxMessage(badCopy(genuine)))
	if got := d0Bytes(t, h); !bytes.Equal(got, genuine.GetBytes()) {
		t.Fatal("a later bad copy replaced the verified body")
	}
	if transactionsPool.PoolsTx.IsProvisional(h) {
		t.Fatal("a later bad copy made the verified body provisional")
	}
	if *charges != 0 {
		t.Fatalf("%d charge(s) for copies this node could not judge", *charges)
	}

	// Gossip of the verified transaction also replaces a provisional body.
	g2 := transfer(t, c, 55)
	deliverExpected(t, badCopy(g2))
	if !transactionsPool.PoolsTx.IsProvisional(g2.Hash.GetBytes()) {
		t.Fatal("the second bad-signature body is not provisional")
	}
	if got := admitToPool(g2); got != admitted {
		t.Fatalf("gossip of the genuine transaction over a provisional body: %v", got)
	}
	if transactionsPool.PoolsTx.IsProvisional(g2.Hash.GetBytes()) || !bytes.Equal(d0Bytes(t, g2.Hash.GetBytes()), g2.GetBytes()) {
		t.Fatal("pool admission of the verified copy did not replace the provisional body")
	}
}

// A provisional body is never pooled: admission of its own (bad) bytes is
// refused like any bad signature, and admitSolicited treats it as absent.
func TestProvisionalBodyNeverPooled(t *testing.T) {
	c, _ := wiredPool(t)
	t.Cleanup(ClearExpectedTxBodies)
	t.Cleanup(clearLiveExpected)
	genuine := transfer(t, c, 56)
	bad := badCopy(genuine)
	deliverExpected(t, bad)
	if got := admitToPool(bad); got == admitted || transactionsPool.PoolsTx.TransactionExists(genuine.Hash.GetBytes()) {
		t.Fatalf("the provisional body's bytes were pooled (%v)", got)
	}
	expectLiveBodies([][]byte{genuine.Hash.GetBytes()})
	if got := admitSolicited(genuine); got != admitted && got != storedSolicited {
		t.Fatalf("an st answer over a provisional body was answered %v - the provisional body counted as present", got)
	}
	if transactionsPool.PoolsTx.IsProvisional(genuine.Hash.GetBytes()) || !bytes.Equal(d0Bytes(t, genuine.Hash.GetBytes()), genuine.GetBytes()) {
		t.Fatal("the st answer did not replace the provisional body")
	}
}

// TestProvisionalNotServed: neither st nor bt serves a provisional D0 body;
// a confirmed one is served by both.
func TestProvisionalNotServed(t *testing.T) {
	c, _ := wiredPool(t)
	ch := withSendChan(t)
	bad := badCopy(transfer(t, c, 57))
	deliverExpected(t, bad)
	if !transactionsPool.PoolsTx.IsProvisional(bad.Hash.GetBytes()) {
		t.Fatal("the bad-signature body is not provisional")
	}
	confirmed := transfer(t, c, 58)
	if err := confirmed.StoreToDBPoolTx(common.TransactionDBPrefix[:]); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"st", "bt"} {
		req, err := GenerateTransactionMsgGT([][]byte{bad.Hash.GetBytes(), confirmed.Hash.GetBytes()}, []byte(kind), tcpip.TransactionTopic)
		if err != nil {
			t.Fatal(err)
		}
		OnMessage(provisionalPeer, req.GetBytes())
		answers := sentAnswers(t, ch)
		if countItems(answers) != 1 || !bytes.Equal(answers[0][0], confirmed.Hash.GetBytes()) {
			t.Fatalf("%s answer: %d item(s) %x - want the confirmed body alone", kind, countItems(answers), answers)
		}
	}
}

func d0Bytes(t *testing.T, h []byte) []byte {
	t.Helper()
	tx, err := transactionsDefinition.LoadFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], h)
	if err != nil {
		t.Fatalf("no D0 body for %x: %v", h[:4], err)
	}
	return tx.GetBytes()
}
