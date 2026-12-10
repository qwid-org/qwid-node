package transactionServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Task 5 fix round 1.

// settledHeight puts the node far enough above height 0 that keys stored
// without a registration record (height 0) count as settled.
func settledHeight(t *testing.T) {
	t.Helper()
	saved := common.GetHeight()
	common.SetHeight(penaltyKeySettleBlocks + 10)
	t.Cleanup(func() { common.SetHeight(saved) })
}

// A verification failure that depends on chain state the receiver may lag
// in - here a key the receiver has never seen registered - must not charge
// the relay that forwarded it.
func TestUnknownKeyFailureDoesNotChargeTheSource(t *testing.T) {
	settledHeight(t)
	sender := m1NewKey(t)
	m1Fund(t, []common.Address{sender.addr}) // spare cover, no registered key
	calls := countPenalties(t)
	tx := sender.signed(t, m1Transfer(sender.addr, 5_000_000, 1))
	OnMessage([4]byte{10, 79, 1, 1}, m1Gossip(t, tcpip.TransactionTopic, tx))
	assertNotAdmitted(t, "unknown key", tx)
	if *calls != 0 {
		t.Fatalf("a transaction signed by a key the receiver does not know charged its source %d time(s)", *calls)
	}
}

// The spare rule is state too: a validly signed transaction from an identity
// with no spare cover here is refused, but not charged.
func TestSpareRuleFailureDoesNotChargeTheSource(t *testing.T) {
	settledHeight(t)
	sender := m1NewKey(t)
	m1Fund(t, nil, sender.addr) // bare: no spare cover
	sender.register(t)
	calls := countPenalties(t)
	tx := sender.signed(t, m1Transfer(sender.addr, 5_000_000, 1))
	OnMessage([4]byte{10, 79, 2, 1}, m1Gossip(t, tcpip.TransactionTopic, tx))
	assertNotAdmitted(t, "spare rule", tx)
	if *calls != 0 {
		t.Fatalf("a spare-rule refusal charged its source %d time(s)", *calls)
	}
}

func corrupted(tx transactionsDefinition.Transaction, owner common.Address) transactionsDefinition.Transaction {
	b := append([]byte(nil), tx.Signature.GetBytes()...)
	b[len(b)/2] ^= 0xFF
	tx.Signature, _ = common.GetSignatureFromBytes(b, owner)
	return tx
}

// An intrinsic failure: a corrupted signature under the sender's registered,
// settled key charges the source.
func TestCorruptedSignatureUnderRegisteredKeyChargesTheSource(t *testing.T) {
	settledHeight(t)
	sender := m1NewKey(t)
	m1Fund(t, []common.Address{sender.addr})
	sender.register(t)
	calls := countPenalties(t)
	tx := corrupted(sender.signed(t, m1Transfer(sender.addr, 5_000_000, 1)), sender.addr)
	OnMessage([4]byte{10, 79, 3, 1}, m1Gossip(t, tcpip.TransactionTopic, tx))
	assertNotAdmitted(t, "corrupted signature", tx)
	if *calls != 1 {
		t.Fatalf("a corrupted signature under a registered key charged its source %d time(s), want 1", *calls)
	}
}

// A sender that registered a key recently may have registered another in a
// block this node has not applied: its failures are not charged.
func TestCorruptedSignatureOfRecentlyRegisteringSenderIsNotCharged(t *testing.T) {
	settledHeight(t)
	sender := m1NewKey(t)
	m1Fund(t, []common.Address{sender.addr})
	sender.register(t)
	if err := pubkeys.StoreRegistration(sender.addr, common.GetHeight()-1, 0); err != nil {
		t.Fatal(err)
	}
	calls := countPenalties(t)
	tx := corrupted(sender.signed(t, m1Transfer(sender.addr, 5_000_000, 1)), sender.addr)
	OnMessage([4]byte{10, 79, 4, 1}, m1Gossip(t, tcpip.TransactionTopic, tx))
	if *calls != 0 {
		t.Fatalf("the failure of a sender with a fresh key registration charged its source %d time(s)", *calls)
	}
}

// A hash that does not match the body is intrinsic.
func TestHashMismatchChargesTheSource(t *testing.T) {
	settledHeight(t)
	sender := m1NewKey(t)
	m1Fund(t, []common.Address{sender.addr})
	sender.register(t)
	calls := countPenalties(t)
	tx := sender.signed(t, m1Transfer(sender.addr, 5_000_000, 1))
	tx.TxData.Amount++ // the body no longer matches the signed hash
	OnMessage([4]byte{10, 79, 5, 1}, m1Gossip(t, tcpip.TransactionTopic, tx))
	if *calls != 1 {
		t.Fatalf("a body that does not match its hash charged its source %d time(s), want 1", *calls)
	}
}

// Minor 3: a full pool must not mask "already confirmed".
func TestFullPoolAnswersAlreadyConfirmedAsKnown(t *testing.T) {
	k := admitSender(t, 1_000_000_000_000)
	fillPool(t, 2, 2, 5)
	tx := k.signed(t, pricedTransfer(k, 1, 1))
	if err := tx.StoreToDBPoolTx(common.TransactionDBPrefix[:]); err != nil {
		t.Fatal(err)
	}
	transactionsPool.MarkTxIncluded(tx.Hash.GetBytes(), 1) // on our chain (R2-COORD-01)
	if got := admitToPool(tx, nil); got != alreadyKnown {
		t.Fatalf("a confirmed transaction resubmitted to a full pool was answered %v", got)
	}
	if err := AdmitLocalTransactions([]transactionsDefinition.Transaction{tx}); err != nil {
		t.Fatalf("a confirmed transaction resubmitted to a full pool was refused: %v", err)
	}
}

// Minor 1: a self-evicted candidate whose body D0 already held (a bx body for
// a block not applied yet) is not released, so the sweep keeps that body.
func TestSelfEvictedCandidateKeepsAnEarlierBody(t *testing.T) {
	k := admitSender(t, 1_000_000_000_000)
	fillPool(t, 2, 2, 5)
	saved := poolAdmitsPriority
	poolAdmitsPriority = func(int64) bool { return true }
	t.Cleanup(func() { poolAdmitsPriority = saved })
	tx := k.signed(t, pricedTransfer(k, 1, 1))
	if err := tx.StoreToDBPoolTx(common.TransactionPoolHashesDBPrefix[:]); err != nil {
		t.Fatal(err)
	}
	if got := admitToPool(tx, nil); got != refusedPoolFull {
		t.Fatalf("a self-evicted candidate was answered %v", got)
	}
	transactionsPool.PoolsTx.SweepReleasedBodies()
	if !inD0(tx.Hash.GetBytes()) {
		t.Fatal("the sweep deleted a body D0 held before the candidate was admitted")
	}
}
