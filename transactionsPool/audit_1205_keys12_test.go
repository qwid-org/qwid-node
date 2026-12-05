package transactionsPool

import (
	"encoding/binary"
	"fmt"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Audit 2026-12-05 KEYS-12: a recovery reveal is kept out of its blocks by
// better-paying traffic only if the pool lets it go. The pool keeps one reveal
// per identity (the oldest bind), protects the oldest-bind reveals - at most
// protectCap - from eviction by price, and the producer finds every pooled
// reveal, however low it pays.

// fakeBinds makes the pool read bind heights from binds (keyed by the
// transaction hash's first two bytes) instead of chain state.
func fakeBinds(t *testing.T, binds map[uint16]int64) {
	t.Helper()
	saved := RevealBindHeightOf
	t.Cleanup(func() { RevealBindHeightOf = saved })
	RevealBindHeightOf = func(tx transactionsDefinition.Transaction) (int64, error) {
		h, ok := binds[binary.BigEndian.Uint16(tx.Hash.GetBytes())]
		if !ok {
			return 0, fmt.Errorf("no bind")
		}
		return h, nil
	}
}

// revealFrom is a reveal of identity id with transaction id n (the hash's first
// two bytes) at gasPrice.
func revealFrom(id uint16, n uint16, gasPrice int64) transactionsDefinition.Transaction {
	tx := transactionsDefinition.Transaction{GasPrice: gasPrice}
	tx.TxData.Recipient = common.RecoveryRevealAddress
	binary.BigEndian.PutUint16(tx.TxParam.Sender.ByteValue[:], id)
	b := make([]byte, common.HashLength)
	binary.BigEndian.PutUint16(b, n)
	b[2] = 0xEE
	tx.Hash.Set(b)
	return tx
}

func transferN(n uint16, gasPrice int64) transactionsDefinition.Transaction {
	tx := transactionsDefinition.Transaction{GasPrice: gasPrice}
	b := make([]byte, common.HashLength)
	binary.BigEndian.PutUint16(b, n)
	tx.Hash.Set(b)
	return tx
}

func TestPoolNeverEvictsRevealForPrice(t *testing.T) {
	fakeBinds(t, map[uint16]int64{1: 10, 2: 20})
	p := NewTransactionPool(10, 0)
	reveal := revealFrom(1, 1, 1)
	p.AddTransaction(reveal, common.Hash{})
	for i := uint16(0); i < 12; i++ {
		p.AddTransaction(transferN(0x100+i, int64(5+i)), common.Hash{})
	}
	if !p.TransactionExists(reveal.Hash.GetBytes()) {
		t.Fatal("a full pool evicted the protected recovery reveal for better-paying transfers")
	}
	if p.NumberOfTransactions() != 10 || p.TransactionExists(transferN(0x100, 5).Hash.GetBytes()) {
		t.Fatal("the cheapest transfer was not the one evicted")
	}
	second := revealFrom(2, 2, 1)
	if !p.AdmitsReveal(second) {
		t.Fatal("a pool full of priced transfers refuses a reveal it would protect")
	}
	if p.AdmitsPriority(1) {
		t.Fatal("a transfer at gas price 1 is admitted to a full pool")
	}
	if _, evicted := p.AddTransactionEvicting(second, common.Hash{}); evicted == nil || binary.BigEndian.Uint16(evicted) < 0x100 {
		t.Fatal("a protected reveal entering a full pool did not evict a transfer")
	}
}

func TestPoolKeepsOneRevealPerIdentityOldestBind(t *testing.T) {
	binds := map[uint16]int64{}
	for n := uint16(1); n <= 50; n++ {
		binds[n] = 1000 - int64(n) // later ones have the older binds
	}
	binds[100] = 2000 // a young bind, paying the most
	fakeBinds(t, binds)
	p := NewTransactionPool(100, 0)
	for n := uint16(1); n <= 50; n++ {
		p.AddTransaction(revealFrom(7, n, 1), common.Hash{})
	}
	if p.NumberOfTransactions() != 1 || !p.TransactionExists(revealFrom(7, 50, 1).Hash.GetBytes()) {
		t.Fatalf("50 reveals of one identity left %d entries; want only the oldest bind", p.NumberOfTransactions())
	}
	young := revealFrom(7, 100, common.MaxGasPrice)
	if !p.RevealSuperseded(young) {
		t.Fatal("a reveal with a younger bind is not reported superseded")
	}
	if _, evicted := p.AddTransactionEvicting(young, common.Hash{}); evicted == nil || evicted[0] != 0 || evicted[1] != 100 {
		t.Fatal("a reveal with a younger bind was pooled beside the identity's older one")
	}
	if p.TransactionExists(young.Hash.GetBytes()) || p.NumberOfTransactions() != 1 {
		t.Fatal("the younger-bind reveal displaced the older one")
	}
	// Equal bind heights: the smaller hash stays.
	fakeBinds(t, map[uint16]int64{3: 5, 4: 5})
	q := NewTransactionPool(100, 0)
	q.AddTransaction(revealFrom(8, 4, 1), common.Hash{})
	q.AddTransaction(revealFrom(8, 3, 1), common.Hash{})
	if q.NumberOfTransactions() != 1 || !q.TransactionExists(revealFrom(8, 3, 1).Hash.GetBytes()) {
		t.Fatal("a tie of bind heights was not broken by the smaller hash")
	}
}

func TestFullPoolWithProtectedRevealsStillAdmitsByPrice(t *testing.T) {
	fakeBinds(t, map[uint16]int64{1: 10, 2: 11})
	p := NewTransactionPool(4, 0) // protects 2
	p.AddTransaction(revealFrom(1, 1, 1), common.Hash{})
	p.AddTransaction(revealFrom(2, 2, 1), common.Hash{})
	p.AddTransaction(transferN(0x100, 5), common.Hash{})
	p.AddTransaction(transferN(0x101, 6), common.Hash{})
	if !p.AdmitsPriority(7) {
		t.Fatal("a full pool whose cheapest entries are protected reveals refuses a better-paying transfer")
	}
	if p.AdmitsPriority(5) {
		t.Fatal("a transfer tying the cheapest priced entry is admitted")
	}
	_, evicted := p.AddTransactionEvicting(transferN(0x102, 7), common.Hash{})
	if evicted == nil || binary.BigEndian.Uint16(evicted) != 0x100 {
		t.Fatal("the better-paying transfer did not evict the cheapest PRICED entry")
	}
	for _, id := range []uint16{1, 2} {
		if !p.TransactionExists(revealFrom(id, id, 1).Hash.GetBytes()) {
			t.Fatal("a protected reveal was evicted")
		}
	}
}

func TestProtectedRevealsCapped(t *testing.T) {
	n := common.MaxProtectedReveals + 1
	binds := map[uint16]int64{}
	for i := 0; i < n; i++ {
		binds[uint16(i+1)] = int64(i) // reveal i+1 has bind height i
	}
	fakeBinds(t, binds)
	p := NewTransactionPool(2*common.MaxProtectedReveals+10, 0)
	// Youngest bind first, so each later reveal displaces a protected one.
	for i := n - 1; i >= 0; i-- {
		p.AddTransaction(revealFrom(uint16(i+1), uint16(i+1), 1), common.Hash{})
	}
	for p.NumberOfTransactions() < 2*common.MaxProtectedReveals+10 {
		k := uint16(0x8000 + p.NumberOfTransactions())
		p.AddTransaction(transferN(k, 5), common.Hash{})
	}
	youngest := revealFrom(uint16(n), uint16(n), 1)
	_, evicted := p.AddTransactionEvicting(transferN(0xF000, 6), common.Hash{})
	if evicted == nil || binary.BigEndian.Uint16(evicted) != uint16(n) {
		t.Fatalf("the reveal past MaxProtectedReveals (youngest bind) was not evicted by price; evicted %x", evicted)
	}
	if p.TransactionExists(youngest.Hash.GetBytes()) {
		t.Fatal("the unprotected reveal stayed")
	}
	// A protected reveal leaving promotes the best unprotected one.
	p2 := NewTransactionPool(4, 0) // protects 2
	p2.AddTransaction(revealFrom(1, 1, 1), common.Hash{})
	p2.AddTransaction(revealFrom(2, 2, 1), common.Hash{})
	p2.AddTransaction(revealFrom(3, 3, 1), common.Hash{}) // unprotected
	p2.DropTransactionByHash(revealFrom(1, 1, 1).Hash.GetBytes())
	p2.AddTransaction(transferN(0x100, 9), common.Hash{})
	p2.AddTransaction(transferN(0x101, 11), common.Hash{})
	if _, ev := p2.AddTransactionEvicting(transferN(0x102, 12), common.Hash{}); ev == nil || binary.BigEndian.Uint16(ev) != 0x100 {
		t.Fatal("the reveal promoted to a freed protected place was evicted by price")
	}
}

func TestPeekRecoveryRevealsBeyondTheBestPaying(t *testing.T) {
	fakeBinds(t, map[uint16]int64{1: 10})
	p := NewTransactionPool(100, 0)
	for i := uint16(0); i < 10; i++ {
		p.AddTransaction(transferN(0x100+i, 100), common.Hash{})
	}
	reveal := revealFrom(1, 1, 1)
	p.AddTransaction(reveal, common.Hash{})
	for _, tx := range p.PeekTransactions(10, 0) {
		if tx.Hash == reveal.Hash {
			t.Fatal("setup: the reveal is among the best-paying")
		}
	}
	got := p.PeekRecoveryReveals()
	if len(got) != 1 || got[0].Hash != reveal.Hash {
		t.Fatalf("PeekRecoveryReveals returned %d transactions, want the pooled reveal", len(got))
	}
}

// overEstimate makes a reveal declare one unit more than its estimate: it may
// not take the lane, so it may not hold a protected place either.
func overEstimate(tx transactionsDefinition.Transaction) transactionsDefinition.Transaction {
	tx.GasUsage = tx.GasUsageEstimate() + 1
	return tx
}

func TestOverEstimateRevealIsNotProtected(t *testing.T) {
	fakeBinds(t, map[uint16]int64{1: 10})
	p := NewTransactionPool(4, 0) // protects 2
	heavy := overEstimate(revealFrom(1, 1, 1))
	p.AddTransaction(heavy, common.Hash{})
	for i, price := range []int64{5, 6, 7} {
		p.AddTransaction(transferN(uint16(0x100+i), price), common.Hash{})
	}
	if len(p.protectedQ) != 0 {
		t.Fatal("a reveal declaring more than its estimate took a protected place")
	}
	_, evicted := p.AddTransactionEvicting(transferN(0x200, 8), common.Hash{})
	if evicted == nil || binary.BigEndian.Uint16(evicted) != 1 {
		t.Fatal("a reveal declaring more than its estimate at gas price 1 was not evicted by a better-paying transfer")
	}
}

func TestEligibleRevealReplacesIneligibleOfSameIdentity(t *testing.T) {
	fakeBinds(t, map[uint16]int64{1: 10, 2: 100, 3: 5})
	p := NewTransactionPool(100, 0)
	old := overEstimate(revealFrom(7, 1, 1)) // the older bind, but ineligible
	p.AddTransaction(old, common.Hash{})
	eligible := revealFrom(7, 2, 1)
	if p.RevealSuperseded(eligible) {
		t.Fatal("an eligible reveal is reported superseded by an ineligible one of its identity")
	}
	if _, evicted := p.AddTransactionEvicting(eligible, common.Hash{}); evicted == nil || binary.BigEndian.Uint16(evicted) != 1 {
		t.Fatal("the eligible reveal did not replace the ineligible one of its identity")
	}
	if p.NumberOfTransactions() != 1 || !p.TransactionExists(eligible.Hash.GetBytes()) {
		t.Fatal("the identity's pool entry is not the eligible reveal")
	}
	// An ineligible reveal, even with an older bind, does not displace it.
	older := overEstimate(revealFrom(7, 3, 1))
	if !p.RevealSuperseded(older) {
		t.Fatal("an ineligible reveal is not superseded by the identity's eligible one")
	}
	p.AddTransaction(older, common.Hash{})
	if !p.TransactionExists(eligible.Hash.GetBytes()) || p.TransactionExists(older.Hash.GetBytes()) {
		t.Fatal("an ineligible reveal displaced the identity's eligible one")
	}
}
