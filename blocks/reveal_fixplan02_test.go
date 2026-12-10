package blocks

// Fix plan 02 (R4-KEYS-01, R4-KEYS-03, review F1): the producer chooses an
// identity's reveal as the pool keeps it, an owner's reveal wins a conflict
// with a transaction of its identity inside the candidate, and an unaffordable
// reveal leaves every node's pool. Producer and pool policy only.

import (
	"encoding/binary"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// revealVariant is f's reveal for key at price and height, lane-eligible
// (declaring its estimate) or not.
func (f recoveryFixture) revealVariant(t *testing.T, key stageBKey, eligible bool, price, height int64) transactionsDefinition.Transaction {
	t.Helper()
	tx := f.reveal(t, f.secret, key, key)
	tx.GasPrice, tx.Height = price, height
	tx.GasUsage = tx.GasUsageEstimate()
	if !eligible {
		tx.GasUsage++
	}
	signIn(t, &tx, key, true)
	return tx
}

// TestRevealChoiceMatchesPool: for every pair of reveals of one identity -
// older or equal bind, eligible or not, cheaper or dearer, older or newer
// height - in both orders, the reveal the pool keeps is the one the producer
// chooses (the parity the plan names).
func TestRevealChoiceMatchesPool(t *testing.T) {
	f := newRecoveryFixture(t)
	other := freshPrimaryKey(t)
	if !f.bindFor(t, f.secret, f.newKey.addr, common.RecoveryBindDelayBlocks+20) ||
		!f.bindFor(t, f.secret, other.addr, common.RecoveryBindDelayBlocks) {
		t.Fatal("setup: binds not stored")
	}
	h := common.GetHeight()
	var all []transactionsDefinition.Transaction
	for _, key := range []stageBKey{f.newKey, other} {
		for _, eligible := range []bool{true, false} {
			for _, price := range []int64{1, common.RecoveryRevealGasPrice} {
				for _, height := range []int64{h - 1, h} {
					all = append(all, f.revealVariant(t, key, eligible, price, height))
				}
			}
		}
	}
	for i, a := range all {
		for j, b := range all {
			if i == j {
				continue
			}
			p := transactionsPool.NewTransactionPool(100, 0)
			p.AddTransaction(a, a.Hash)
			p.AddTransaction(b, b.Hash)
			got := p.PeekRecoveryReveals()
			if len(got) != 1 {
				t.Fatalf("pair %d,%d: the pool holds %d reveals of one identity", i, j, len(got))
			}
			chosen := chooseReveals([]transactionsDefinition.Transaction{a, b}, h+1)
			if _, ok := chosen[got[0].Hash]; !ok || len(chosen) != 1 {
				t.Fatalf("pair %d,%d: the pool keeps %x, the producer chooses %v", i, j, got[0].Hash[:4], chosen)
			}
		}
	}
}

// TestOwnerRevealWinsCandidateConflict: a better-paying transfer of the
// identity (a forger of its broken key) that leaves too little for the
// owner's reveal does not hold the reveal out of the candidate - the transfer
// waits - and the block check accepts the candidate, so the producer's
// re-selection (fix plan 01) has nothing to name.
func TestOwnerRevealWinsCandidateConflict(t *testing.T) {
	defer account.TakeWriterForTest()()

	f := newRecoveryFixture(t)
	if !f.bindFor(t, f.secret, f.newKey.addr, common.RecoveryBindDelayBlocks) {
		t.Fatal("setup: bind not stored")
	}
	h := common.GetHeight()
	reveal := f.revealVariant(t, f.newKey, true, common.RecoveryRevealGasPrice, h)
	revealFee, _ := reveal.CalcFee()
	balance := account.GetAccount(f.owner.addr.ByteValue, h).Balance
	drain := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: f.owner.addr, SendingTime: 1, Nonce: 12},
		TxData:  transactionsDefinition.TxData{Recipient: testAddress(0x77)},
		Height:  h, GasPrice: 1000,
	}
	drain.GasUsage = drain.MinGasUsage()
	drainFee, _ := drain.CalcFee()
	drain.TxData.Amount = balance - drainFee - revealFee + 1 // one of the two fits
	f.owner.sign(t, &drain)
	freshMainPool(t, drain, reveal)

	got := AssembleCandidate([]transactionsDefinition.Transaction{drain, reveal}, h+1) // price order
	if !containsTx(got, reveal.Hash) || containsTx(got, drain.Hash) {
		t.Fatalf("candidate carries the reveal %v, the draining transfer %v; want the reveal alone", containsTx(got, reveal.Hash), containsTx(got, drain.Hash))
	}
	if !transactionsPool.PoolsTx.TransactionExists(drain.Hash.GetBytes()) {
		t.Fatal("the transfer that does not fit beside the reveal was evicted, not held back")
	}
	last := parentAt(t, h)
	var hashes []common.Hash
	for _, tx := range got {
		hashes = append(hashes, tx.Hash)
	}
	pooled(t, got...)
	if _, _, err := CheckBlockTransfers(childOf(last, hashes...), last, nil, true, NoAttestationSettlement(last)); err != nil {
		t.Fatalf("the block check refuses the candidate carrying the owner's reveal: %v", err)
	}
}

// TestUnaffordableRevealPrunedOnEveryNode (review F1, R4-KEYS-03): with the
// 1,000 protected places held by older binds, a pooled reveal whose identity
// no longer holds its fee leaves the pool after the next block on every node.
func TestUnaffordableRevealPrunedOnEveryNode(t *testing.T) {
	defer account.TakeWriterForTest()()

	f := newRecoveryFixture(t)
	if !f.bindFor(t, f.secret, f.newKey.addr, common.RecoveryBindDelayBlocks) {
		t.Fatal("setup: bind not stored")
	}
	h := common.GetHeight()
	reveal := f.revealVariant(t, f.newKey, true, common.RecoveryRevealGasPrice, h)
	// Other identities' reveals with older binds (fee 0, affordable) fill
	// the protected places; the fixture's reveal is judged on chain state.
	saved := transactionsPool.RevealBindHeightOf
	t.Cleanup(func() { transactionsPool.RevealBindHeightOf = saved })
	transactionsPool.RevealBindHeightOf = func(tx transactionsDefinition.Transaction, asOf int64) (int64, error) {
		if tx.Hash == reveal.Hash {
			return saved(tx, asOf)
		}
		return int64(binary.BigEndian.Uint16(tx.Hash.GetBytes()[:2])), nil
	}
	freshMainPool(t)
	for i := 1; i <= common.MaxProtectedReveals; i++ {
		tx := transactionsDefinition.Transaction{TxData: transactionsDefinition.TxData{Recipient: common.RecoveryRevealAddress}, Height: h}
		binary.BigEndian.PutUint16(tx.TxParam.Sender.ByteValue[:], uint16(i))
		b := make([]byte, common.HashLength)
		binary.BigEndian.PutUint16(b, uint16(i))
		tx.Hash.Set(b)
		transactionsPool.PoolsTx.AddTransaction(tx, tx.Hash)
	}
	transactionsPool.PoolsTx.AddTransaction(reveal, reveal.Hash)
	if !transactionsPool.PoolsTx.TransactionExists(reveal.Hash.GetBytes()) || len(transactionsPool.PoolsTx.ProtectedReveals()) != common.MaxProtectedReveals {
		t.Fatal("setup: the fixture's reveal is not pooled beside 1,000 protected reveals")
	}
	for _, tx := range transactionsPool.PoolsTx.ProtectedReveals() {
		if tx.Hash == reveal.Hash {
			t.Fatal("setup: the fixture's reveal holds a protected place")
		}
	}
	account.SetBalance(f.owner.addr.ByteValue, 0) // its funds left through another node's block
	afterBlockPoolCleanup(h)
	if transactionsPool.PoolsTx.TransactionExists(reveal.Hash.GetBytes()) {
		t.Fatal("a reveal whose identity cannot pay its fee stayed pooled")
	}
	if n := len(transactionsPool.PoolsTx.ProtectedReveals()); n != common.MaxProtectedReveals {
		t.Fatalf("the prune dropped affordable protected reveals: %d left", n)
	}
}

// TestCandidateCarriesOwnerRevealNotCopier is lane r4-keys'
// TestResearchR4KeysCopierRevealIsBuildableWhileOwnersIsOut made to pin the
// pool-to-candidate chain (review F6 c): the copier's lane-eligible reveal on
// a younger bind is pooled first, the owner's ineligible reveal on the older
// bind supersedes it, and the producer's candidate carries the owner's.
func TestCandidateCarriesOwnerRevealNotCopier(t *testing.T) {
	f := newRecoveryFixture(t)
	copierKey := freshPrimaryKey(t)
	if !f.bindFor(t, f.secret, f.newKey.addr, common.RecoveryBindDelayBlocks+20) ||
		!f.bindFor(t, f.secret, copierKey.addr, common.RecoveryBindDelayBlocks) {
		t.Fatal("setup: binds not stored")
	}
	h := common.GetHeight()
	owner := f.revealVariant(t, f.newKey, false, common.RecoveryRevealGasPrice, h)
	copier := f.revealVariant(t, copierKey, true, 4*common.RecoveryRevealGasPrice, h)
	freshMainPool(t, copier)
	transactionsPool.PoolsTx.AddTransaction(owner, owner.Hash)
	if !transactionsPool.PoolsTx.TransactionExists(owner.Hash.GetBytes()) || transactionsPool.PoolsTx.TransactionExists(copier.Hash.GetBytes()) {
		t.Fatal("the owner's reveal (older bind) did not supersede the copier's pooled one")
	}
	txs := transactionsPool.PoolsTx.PeekTransactions(int(common.MaxTransactionsPerBlock), 0)
	got := AssembleCandidate(txs, h+1)
	if !containsTx(got, owner.Hash) || containsTx(got, copier.Hash) {
		t.Fatalf("candidate carries the owner's reveal %v, the copier's %v", containsTx(got, owner.Hash), containsTx(got, copier.Hash))
	}
}
