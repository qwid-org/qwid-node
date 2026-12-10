package blocks

import (
	"bytes"
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Audit 2026-12-05 KEYS-12 (mitigation, producer policy): a reveal publishes
// the recovery secret, and whoever copies it from the mempool may bind it and
// wait out RecoveryBindDelayBlocks. The owner's head start is those blocks, so
// better-paying traffic must not keep the owner's reveal out of them, and a
// copier's reveal must not win a block over the owner's by paying more. No
// validity rule changes: a block ordering or omitting reveals otherwise stays
// valid.

// pricedTransfer is a plain transfer of the given price and declared gas.
func pricedTransfer(marker byte, price, gas int64) transactionsDefinition.Transaction {
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{Sender: testAddress(0xA0), Nonce: int64(marker)},
		TxData:  transactionsDefinition.TxData{Recipient: testAddress(0xA1), Amount: 1},
		Height:  common.GetHeight(), GasPrice: price, GasUsage: gas,
	}
	_ = tx.CalcHashAndSet()
	return tx
}

func containsTx(txs []transactionsDefinition.Transaction, h common.Hash) bool {
	for _, tx := range txs {
		if tx.Hash == h {
			return true
		}
	}
	return false
}

func TestCandidateTakesRevealsBeforePricedTransactions(t *testing.T) {
	defer account.TakeWriterForTest()()

	f := newRecoveryFixture(t)
	if !f.bindFor(t, f.secret, f.newKey.addr, common.RecoveryBindDelayBlocks) {
		t.Fatal("setup: bind not stored")
	}
	reveal := f.reveal(t, f.secret, f.newKey, f.newKey) // gas price 1
	reveal.GasUsage = reveal.MinGasUsage()              // what the tools declare
	signIn(t, &reveal, f.newKey, true)
	freshMainPool(t)
	// Funds for all twenty: the producer filter evicts a transfer its sender
	// cannot pay (fix plan 01 C3, D6), which would leave nothing to skip.
	account.SetBalance(testAddress(0xA0).ByteValue, 100_000_000_000)

	// Better-paying transfers that alone fill the block's gas budget, best
	// first, as the pool serves them; the reveal comes last.
	big := common.MaxGasUsagePerBlock / 12
	var txs []transactionsDefinition.Transaction
	for i := 0; i < 20; i++ {
		txs = append(txs, pricedTransfer(byte(i), 100, big))
	}
	small := pricedTransfer(0xEE, 50, 1)
	txs = append(txs, small, reveal)

	got := AssembleCandidate(txs, common.GetHeight()+1)
	if len(got) == 0 || got[0].Hash != reveal.Hash {
		t.Fatal("the recovery reveal at gas price 1 is not the first transaction of the candidate")
	}
	var gas int64
	for _, tx := range got {
		gas += tx.GasUsage
	}
	if gas > common.MaxGasUsagePerBlock {
		t.Fatalf("candidate declares %d gas, over the block budget %d", gas, common.MaxGasUsagePerBlock)
	}
	// A transaction that does not fit is skipped, not the end of the block.
	if !containsTx(got, small.Hash) {
		t.Fatal("a transfer that still fits after one that did not was left out: the budget loop stops instead of skipping")
	}
}

func TestCompetingRevealsKeepOldestBind(t *testing.T) {
	f := newRecoveryFixture(t)
	copier := freshPrimaryKey(t)
	// The owner's bind is older; the copier bound the secret it read in the
	// mempool later, for its own key, and pays far more.
	if !f.bindFor(t, f.secret, f.newKey.addr, common.RecoveryBindDelayBlocks+40) ||
		!f.bindFor(t, f.secret, copier.addr, common.RecoveryBindDelayBlocks) {
		t.Fatal("setup: binds not stored")
	}
	owner := f.reveal(t, f.secret, f.newKey, f.newKey)
	stolen := f.reveal(t, f.secret, copier, copier)
	stolen.GasPrice = common.MaxGasPrice
	signIn(t, &stolen, copier, true)
	freshMainPool(t)

	height := common.GetHeight() + 1
	for _, order := range [][]transactionsDefinition.Transaction{{stolen, owner}, {owner, stolen}} {
		got := FilterUnbuildableTransactions(append([]transactionsDefinition.Transaction(nil), order...), height)
		if len(got) != 1 || got[0].Hash != owner.Hash {
			t.Fatal("the producer filter did not keep the reveal with the oldest bind")
		}
	}

	// Equal bind heights: the smaller hash, so every producer chooses alike.
	g := newRecoveryFixture(t)
	other := freshPrimaryKey(t)
	g.bindFor(t, g.secret, g.newKey.addr, common.RecoveryBindDelayBlocks)
	g.bindFor(t, g.secret, other.addr, common.RecoveryBindDelayBlocks)
	a := g.reveal(t, g.secret, g.newKey, g.newKey)
	b := g.reveal(t, g.secret, other, other)
	want := a
	if bytes.Compare(b.Hash.GetBytes(), a.Hash.GetBytes()) < 0 {
		want = b
	}
	for _, order := range [][]transactionsDefinition.Transaction{{a, b}, {b, a}} {
		got := FilterUnbuildableTransactions(append([]transactionsDefinition.Transaction(nil), order...), height)
		if len(got) != 1 || got[0].Hash != want.Hash {
			t.Fatal("a tie of bind heights was not broken by the transaction hash")
		}
	}
}

// A reveal that cannot apply yet - its bind has not matured - gets no place
// in the lane and stays pooled; one that can never apply - the commitment it
// opens is gone - is dropped from the pool, so dead reveals do not stay
// beyond eviction.
func TestRevealLaneOnlyForUsableReveals(t *testing.T) {
	f := newRecoveryFixture(t)
	f.bindFor(t, f.secret, f.newKey.addr, 10)
	young := f.reveal(t, f.secret, f.newKey, f.newKey)
	freshMainPool(t, young)
	if got := AssembleCandidate([]transactionsDefinition.Transaction{young}, common.GetHeight()+1); len(got) != 0 {
		t.Fatal("a reveal whose bind has not matured was put in the candidate")
	}
	if !transactionsPool.PoolsTx.TransactionExists(young.Hash.GetBytes()) {
		t.Fatal("a reveal waiting for its bind to mature was dropped from the pool")
	}

	g := newRecoveryFixture(t)
	g.bindFor(t, g.secret, g.newKey.addr, common.RecoveryBindDelayBlocks)
	dead := g.reveal(t, g.secret, g.newKey, g.newKey)
	freshMainPool(t, dead)
	acc := account.GetAccount(g.owner.addr.ByteValue, 0)
	acc.RecoveryCommit = g.next.ByteValue // consumed by another reveal
	account.SetAccountForTest(acc)
	if got := AssembleCandidate([]transactionsDefinition.Transaction{dead}, common.GetHeight()+1); len(got) != 0 {
		t.Fatal("a reveal of a consumed commitment was put in the candidate")
	}
	if transactionsPool.PoolsTx.TransactionExists(dead.Hash.GetBytes()) {
		t.Fatal("a reveal that can never apply stayed pooled")
	}
}

func TestRevealLaneHoldsAtMostMaxRevealsPerBlock(t *testing.T) {
	var txs []transactionsDefinition.Transaction
	bindHeight := map[common.Hash]int64{}
	for i := 0; i < MaxRevealsPerBlock+5; i++ {
		tx := pricedTransfer(byte(i), 1, 1)
		tx.TxData.Recipient = common.RecoveryRevealAddress
		tx.TxParam.Sender = testAddress(byte(i))
		_ = tx.CalcHashAndSet()
		bindHeight[tx.Hash] = int64(1000 - i) // later ones have the older binds
		txs = append(txs, tx)
	}
	transfer := pricedTransfer(0xF0, 100, 1)
	txs = append([]transactionsDefinition.Transaction{transfer}, txs...)
	got := revealsFirst(txs, bindHeight)
	if len(got) != len(txs) {
		t.Fatalf("the lane lost transactions: %d of %d", len(got), len(txs))
	}
	for i := 0; i < MaxRevealsPerBlock; i++ {
		if !got[i].IsRecoveryReveal() {
			t.Fatalf("position %d of the lane is not a reveal", i)
		}
		if i > 0 && bindHeight[got[i-1].Hash] > bindHeight[got[i].Hash] {
			t.Fatal("the lane is not ordered oldest bind first")
		}
	}
	if got[MaxRevealsPerBlock].Hash != transfer.Hash {
		t.Fatal("past the lane, the rest keeps its price order")
	}
}

// After the block that recovers an identity is applied - on any node, not
// only one that produces - the identity's other pooled reveal leaves the
// pool: it can never apply, and it must not hold a protected place.
func TestDeadRevealsSweptOnEveryNode(t *testing.T) {
	defer account.TakeWriterForTest()()

	f := newRecoveryFixture(t)
	copier := freshPrimaryKey(t)
	f.bindFor(t, f.secret, f.newKey.addr, common.RecoveryBindDelayBlocks+40)
	f.bindFor(t, f.secret, copier.addr, common.RecoveryBindDelayBlocks)
	owner := f.reveal(t, f.secret, f.newKey, f.newKey)
	stolen := f.reveal(t, f.secret, copier, copier)
	freshMainPool(t, stolen) // this node only saw the copier's reveal

	height := common.GetHeight() + 1
	if err := ProcessTransaction(owner, height, 0); err != nil { // another producer's block
		t.Fatal(err)
	}
	afterBlockPoolCleanup(height)
	if transactionsPool.PoolsTx.TransactionExists(stolen.Hash.GetBytes()) {
		t.Fatal("a reveal of an identity recovered by the applied block stayed pooled")
	}
}

// A lane reveal declaring more gas than its estimate, or past the lane's
// share of the block gas, gets no priority; priced transactions still enter.
func TestRevealLaneGasShare(t *testing.T) {
	defer account.TakeWriterForTest()()

	f := newRecoveryFixture(t)
	f.bindFor(t, f.secret, f.newKey.addr, common.RecoveryBindDelayBlocks)
	heavy := f.reveal(t, f.secret, f.newKey, f.newKey)
	heavy.GasUsage = common.MaxGasUsage // a reveal runs no EVM
	signIn(t, &heavy, f.newKey, true)
	freshMainPool(t)
	// Funds for all twelve: the producer filter evicts a transfer its
	// sender cannot pay (fix plan 01 C3, D6).
	account.SetBalance(testAddress(0xA0).ByteValue, 100_000_000_000)
	big := common.MaxGasUsagePerBlock / 12
	var txs []transactionsDefinition.Transaction
	for i := 0; i < 12; i++ {
		txs = append(txs, pricedTransfer(byte(i), 100, big))
	}
	txs = append(txs, heavy)
	got := AssembleCandidate(txs, common.GetHeight()+1)
	if len(got) == 0 || got[0].Hash == heavy.Hash {
		t.Fatal("a reveal declaring more gas than its estimate took lane priority")
	}
	priced := 0
	for _, tx := range got {
		if !tx.IsRecoveryReveal() {
			priced++
		}
	}
	if priced != 12 {
		t.Fatalf("%d of the 12 priced transfers entered the block, want all", priced)
	}

	// The lane's share: reveals of 5M gas each, at their estimate; only
	// those fitting in RevealLaneGasShare go first.
	const each = 5_000_000
	optLen := (each - 30000) / 100
	bindHeight := map[common.Hash]int64{}
	var lane []transactionsDefinition.Transaction
	for i := 0; i < 4; i++ {
		tx := pricedTransfer(byte(0x40+i), 1, 0)
		tx.TxData.Recipient = common.RecoveryRevealAddress
		tx.TxData.Amount = 0
		tx.TxData.OptData = make([]byte, optLen)
		tx.TxParam.Sender = testAddress(byte(0x40 + i))
		tx.GasUsage = tx.GasUsageEstimate()
		_ = tx.CalcHashAndSet()
		bindHeight[tx.Hash] = int64(i)
		lane = append(lane, tx)
	}
	transfer := pricedTransfer(0xF1, 100, 1)
	ordered := revealsFirst(append([]transactionsDefinition.Transaction{transfer}, lane...), bindHeight)
	var laneGas int64
	n := 0
	for _, tx := range ordered {
		if !tx.IsRecoveryReveal() {
			break
		}
		laneGas += tx.GasUsage
		n++
	}
	if laneGas > common.RevealLaneGasShare || n != int(common.RevealLaneGasShare/lane[0].GasUsage) {
		t.Fatalf("the lane took %d reveals declaring %d gas; its share is %d", n, laneGas, common.RevealLaneGasShare)
	}
	if ordered[n].Hash != transfer.Hash {
		t.Fatal("past the lane's gas share a reveal kept priority over the priced transfer")
	}
}

// The pool protects only reveals the lane takes: the same predicate
// (transactionsDefinition.RevealLaneEligible) decides both, so a protected
// place always drains through the lane.
func TestProtectedRevealsAreLaneEligible(t *testing.T) {
	binds := map[common.Hash]int64{}
	saved := transactionsPool.RevealBindHeightOf
	t.Cleanup(func() { transactionsPool.RevealBindHeightOf = saved })
	transactionsPool.RevealBindHeightOf = func(tx transactionsDefinition.Transaction, _ int64) (int64, error) {
		return binds[tx.Hash], nil
	}
	pool := transactionsPool.NewTransactionPool(40, 0) // protects 20
	var all []transactionsDefinition.Transaction
	for i := 0; i < 30; i++ {
		tx := pricedTransfer(byte(0x60+i), int64(1+i%3), 0)
		tx.TxData.Recipient = common.RecoveryRevealAddress
		tx.TxData.Amount = 0
		tx.TxParam.Sender = testAddress(byte(0x60 + i))
		tx.GasUsage = tx.GasUsageEstimate()
		if i%2 == 1 {
			tx.GasUsage++ // ineligible, with the OLDER binds
		}
		_ = tx.CalcHashAndSet()
		binds[tx.Hash] = int64(100 - i)
		pool.AddTransaction(tx, tx.Hash)
		all = append(all, tx)
	}
	// Priced transfers first, as the pool serves them: whatever the lane does
	// not take stays behind the first of them.
	for i := 0; i < 5; i++ {
		tx := pricedTransfer(byte(0xC0+i), 50, 1)
		pool.AddTransaction(tx, tx.Hash)
		all = append([]transactionsDefinition.Transaction{tx}, all...)
	}
	protected := pool.ProtectedReveals()
	if len(protected) == 0 {
		t.Fatal("setup: nothing protected")
	}
	ordered := revealsFirst(all, binds)
	inLane := map[common.Hash]bool{}
	for _, tx := range ordered {
		if !tx.IsRecoveryReveal() {
			break
		}
		inLane[tx.Hash] = true
	}
	for _, tx := range protected {
		if !inLane[tx.Hash] {
			t.Fatalf("protected reveal %x (gas %d, estimate %d) is not taken by the lane", tx.Hash.GetBytes()[:4], tx.GasUsage, tx.GasUsageEstimate())
		}
	}
}

func TestRecoveryPoolKeyCapacityAndExpiry(t *testing.T) {
	defer account.TakeWriterForTest()()
	f := newRecoveryFixture(t)
	f.bindFor(t, f.secret, f.newKey.addr, common.RecoveryBindDelayBlocks)
	tx := f.reveal(t, f.secret, f.newKey, f.newKey)
	tx.GasUsage = tx.GasUsageEstimate()
	signIn(t, &tx, f.newKey, true)
	h := common.GetHeight()
	for i := 2; i < common.MaxKeysPerIdentity-1; i++ {
		registerKey(t, enclosed(t, freshPrimaryKey(t), f.owner.addr, true))
	}
	freshMainPool(t)
	p := transactionsPool.PoolsTx
	if !p.AdmitsReveal(tx) || !p.AddTransaction(tx, tx.Hash) || len(p.ProtectedReveals()) != 1 {
		t.Fatal("31 active keys should leave room for recovery")
	}
	if p.PruneDeadReveals(h-2, 1) != 1 || !p.AddTransaction(tx, tx.Hash) {
		t.Fatal("rewinding below the transaction window must release the place and allow later readmission")
	}
	if p.PruneDeadReveals(h+common.MaxTransactionAgeBlocks, 1) != 1 {
		t.Fatal("expired transaction remained pooled")
	}
	if !p.AddTransaction(tx, tx.Hash) {
		t.Fatal("valid signed reveal should be admitted again at original tip")
	}
	registerKey(t, enclosed(t, freshPrimaryKey(t), f.owner.addr, true))
	if _, err := transactionsDefinition.RevealBindHeight(tx, h); !errors.Is(err, transactionsDefinition.ErrRevealKeyLimit) {
		t.Fatalf("32 active keys: %v", err)
	}
	afterBlockPoolCleanup(h)
	if p.TransactionExists(tx.Hash.GetBytes()) || p.AdmitsReveal(tx) || p.AddTransaction(tx, tx.Hash) {
		t.Fatal("a full identity retained or acquired a pool place")
	}
}
