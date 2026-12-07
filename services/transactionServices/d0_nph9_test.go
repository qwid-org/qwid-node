package transactionServices

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Audit 2026-12-04, new issues 1 (D0 leak) and 2 (NP-H9).
//
// The full-pool guard tested "more than MaxTransactionInPool" entries, which
// the pool never holds (it evicts at the capacity), so it never fired: a
// full pool verified every gossiped transaction, admitted the cheap ones only
// to evict them at once, and wrote their bodies to D0 anyway - where nothing
// ever deleted them.

// fillPool makes PoolsTx a pool of the given capacity holding n entries of
// the given gas price, each with a D0 body; it returns their hashes.
func fillPool(t *testing.T, capacity, n int, price int64) [][]byte {
	t.Helper()
	transactionsPool.PoolsTx = transactionsPool.NewTransactionPool(capacity, 0)
	hashes := [][]byte{}
	for i := 0; i < n; i++ {
		tx := transactionsDefinition.Transaction{GasPrice: price}
		b := make([]byte, common.HashLength)
		b[0], b[1] = 0xF1, byte(i)
		tx.Hash.Set(b)
		if !transactionsPool.PoolsTx.AddTransaction(tx, tx.Hash) {
			t.Fatal("filler not added")
		}
		if err := database.MainDB.Put(append(append([]byte{}, common.TransactionPoolHashesDBPrefix[:]...), b...), []byte{1}); err != nil {
			t.Fatal(err)
		}
		hashes = append(hashes, b)
	}
	return hashes
}

func inD0(h []byte) bool {
	return transactionsDefinition.CheckFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], h)
}

func pricedTransfer(k m1Key, price, nonce int64) transactionsDefinition.Transaction {
	tx := m1Transfer(k.addr, 5_000_000, nonce)
	tx.GasPrice = price
	return tx
}

// Guard boundary, local path: at exactly the capacity a transaction that
// does not outbid the cheapest entry is refused, and nothing is stored.
func TestFullPoolRefusesNonOutbiddingTransactionAndStoresNothing(t *testing.T) {
	k := admitSender(t, 1_000_000_000_000)
	fillPool(t, 2, 2, 5)
	for _, price := range []int64{1, 5} {
		tx := k.signed(t, pricedTransfer(k, price, price))
		err := AdmitLocalTransactions([]transactionsDefinition.Transaction{tx})
		if err == nil || !strings.Contains(err.Error(), "full") {
			t.Fatalf("gas price %d at a full pool was answered %v", price, err)
		}
		if inD0(tx.Hash.GetBytes()) {
			t.Errorf("gas price %d: a refused transaction was written to D0", price)
		}
		if transactionsPool.PoolsTx.TransactionExists(tx.Hash.GetBytes()) {
			t.Errorf("gas price %d: a refused transaction is pooled", price)
		}
	}
}

// One below the capacity the guard does not fire.
func TestPoolBelowCapacityAdmitsCheapTransaction(t *testing.T) {
	k := admitSender(t, 1_000_000_000_000)
	fillPool(t, 3, 2, 5)
	tx := k.signed(t, pricedTransfer(k, 1, 1))
	if err := AdmitLocalTransactions([]transactionsDefinition.Transaction{tx}); err != nil {
		t.Fatalf("a pool with room refused: %v", err)
	}
	if !inD0(tx.Hash.GetBytes()) {
		t.Fatal("an admitted transaction has no D0 body")
	}
}

// A full pool still takes a transaction that outbids its cheapest entry: the
// guard must not freeze the fee market. The evicted entry's body is swept.
func TestFullPoolAdmitsOutbiddingTransactionAndSweepsTheEvicted(t *testing.T) {
	k := admitSender(t, 1_000_000_000_000)
	fillers := fillPool(t, 2, 2, 5)
	tx := k.signed(t, pricedTransfer(k, 10, 1))
	OnMessage([4]byte{10, 78, 1, 1}, m1Gossip(t, tcpip.TransactionTopic, tx))
	if !transactionsPool.PoolsTx.TransactionExists(tx.Hash.GetBytes()) || !inD0(tx.Hash.GetBytes()) {
		t.Fatal("a full pool refused a transaction that outbids its cheapest entry")
	}
	transactionsPool.PoolsTx.SweepReleasedBodies()
	left := 0
	for _, h := range fillers {
		if inD0(h) {
			left++
		}
		if inD0(h) != transactionsPool.PoolsTx.TransactionExists(h) {
			t.Errorf("filler %x: D0 body %v, pooled %v", h[:2], inD0(h), transactionsPool.PoolsTx.TransactionExists(h))
		}
	}
	if left != 1 {
		t.Fatalf("%d filler bodies left, want 1 (one evicted)", left)
	}
}

// The guard keeps its purpose: a transaction that cannot enter a full pool is
// refused before its signature is verified. A forged cheap one therefore
// costs no verification and does not count as a failed verification.
func TestFullPoolSkipsVerificationOfNonOutbiddingGossip(t *testing.T) {
	victim, forger := m1NewKey(t), m1NewKey(t)
	m1Fund(t, []common.Address{victim.addr})
	victim.register(t)
	fillPool(t, 2, 2, 5)
	tx := m1Forged(t, victim, forger) // gas price 1
	calls := countPenalties(t)
	OnMessage([4]byte{10, 78, 2, 1}, m1Gossip(t, tcpip.TransactionTopic, tx))
	if *calls != 0 {
		t.Fatalf("a transaction a full pool cannot take was verified (source charged %d time(s))", *calls)
	}
	assertNotAdmitted(t, "full pool", tx)
}

// Self-eviction: should the pool still evict the candidate itself (it raced
// another admission past the guard), the body is not stored.
func TestSelfEvictedCandidateIsNotStored(t *testing.T) {
	k := admitSender(t, 1_000_000_000_000)
	fillPool(t, 2, 2, 5)
	saved := poolAdmitsPriority
	poolAdmitsPriority = func(int64) bool { return true } // the race: the guard said yes
	t.Cleanup(func() { poolAdmitsPriority = saved })
	tx := k.signed(t, pricedTransfer(k, 1, 1))
	if got := admitToPool(tx, nil); got != refusedPoolFull {
		t.Fatalf("a self-evicted candidate was answered %v", got)
	}
	if inD0(tx.Hash.GetBytes()) {
		t.Error("a self-evicted candidate was written to D0")
	}
	if transactionsPool.PoolsTx.PendingSpend(k.addr.GetBytes()) != 0 {
		t.Error("a self-evicted candidate left a pending spend")
	}
}

func countPenalties(t *testing.T) *int {
	t.Helper()
	n := new(int)
	saved := penalizeSource
	penalizeSource = func([4]byte) { *n++ }
	t.Cleanup(func() { penalizeSource = saved })
	return n
}

// NP-H9: the source of transactions that fail verification is charged - once
// per message, however many of its transactions fail.
func TestFailedVerificationChargesTheSourceOncePerMessage(t *testing.T) {
	settledHeight(t)
	victim, forger := m1NewKey(t), m1NewKey(t)
	m1Fund(t, []common.Address{victim.addr})
	victim.register(t)
	calls := countPenalties(t)
	a, b, c := m1Forged(t, victim, forger), m1Forged(t, victim, forger), m1Forged(t, victim, forger)
	b.TxParam.Nonce, c.TxParam.Nonce = 10, 11
	forger.sign(t, &b)
	forger.sign(t, &c)
	b.Signature, _ = common.GetSignatureFromBytes(b.Signature.GetBytes(), victim.addr)
	c.Signature, _ = common.GetSignatureFromBytes(c.Signature.GetBytes(), victim.addr)
	OnMessage([4]byte{10, 78, 3, 1}, m1Gossip(t, tcpip.TransactionTopic, a, b, c))
	if *calls != 1 {
		t.Fatalf("a frame with three forged transactions charged its source %d time(s), want 1", *calls)
	}
	valid := victim.signed(t, m1Transfer(victim.addr, 5_000_000, 1))
	OnMessage([4]byte{10, 78, 3, 2}, m1Gossip(t, tcpip.TransactionTopic, valid))
	if *calls != 1 {
		t.Fatalf("a frame of valid transactions charged its source")
	}
}

// Wired to the real penalty: an unregistered source is banned.
func TestFailedVerificationBansAnUntrustedSource(t *testing.T) {
	settledHeight(t)
	victim, forger := m1NewKey(t), m1NewKey(t)
	m1Fund(t, []common.Address{victim.addr})
	victim.register(t)
	peer := [4]byte{10, 78, 4, 1}
	OnMessage(peer, m1Gossip(t, tcpip.TransactionTopic, m1Forged(t, victim, forger)))
	if !tcpip.IsIPBanned(peer) {
		t.Fatal("the source of a forged transaction went unpenalised")
	}
}
