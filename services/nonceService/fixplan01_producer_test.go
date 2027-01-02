package nonceServices

// Fix plan 01 (R4-POOL-01, R2-NETWORK-08, P01-5) through the REAL producer
// path: transactions enter through pool admission
// (transactionServices.AdmitLocalTransactions -> admitToPool) or, to reach
// the producer filter past admission, through PoolsTx.AddTransaction; the
// producer runs produceCandidate - readCandidate, blocks.AssembleCandidate,
// services.CreateBlockFromNonceMessage, services.CheckOwnCandidate and the
// re-select loop - and the broadcast block is read off the self-nonce link,
// as the node's own `bl` handler receives it. The reproducers of lanes
// r4-pool and r4-refute-pool01 (run 4, 731543a), their final assertions
// turned into those of the fixed layers.

import (
	"github.com/qwid-org/qwid-node/internal/testkeys"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/message"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

type r4Key struct {
	s    oqs.Signature
	addr common.Address
}

// r4NewSender is a registered primary key whose account is opened (spare
// commitment) and holds balance.
func r4NewSender(t *testing.T, balance int64) *r4Key {
	t.Helper()
	k := &r4Key{}
	if err := k.s.Init(common.SigName(), nil); err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	pub, err := k.s.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	if k.addr, err = testkeys.ID(pub, true); err != nil {
		t.Fatal(err)
	}
	var pk common.PubKey
	if err := testkeys.Init(&pk, pub, k.addr); err != nil {
		t.Fatal(err)
	}
	pk.Primary = true
	pk.Address = k.addr
	pk.MainAddress = k.addr
	if err := blocks.StorePubKey(pk); err != nil {
		t.Fatal(err)
	}
	if err := blocks.StorePubKeyInPatriciaTrie(pk, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	account.SetAccountForTest(account.Account{Address: k.addr.ByteValue, Balance: balance, SpareCommit: [common.AddressLength]byte{0xEE, 0x01}})
	return k
}

func (k *r4Key) signed(t *testing.T, tx transactionsDefinition.Transaction) transactionsDefinition.Transaction {
	t.Helper()
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	msg, err := common.SigningMessage(common.KindTx, tx.Hash.GetBytes())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := k.s.Sign(msg)
	if err != nil {
		t.Fatal(err)
	}
	if tx.Signature, err = common.GetSignatureFromBytes(append([]byte{0}, raw...), k.addr); err != nil {
		t.Fatal(err)
	}
	return tx
}

func (k *r4Key) transfer(t *testing.T, amount, nonce, price int64) transactionsDefinition.Transaction {
	t.Helper()
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1, Nonce: nonce},
		TxData:  transactionsDefinition.TxData{Recipient: common.Address{ByteValue: [common.AddressLength]byte{0x42, 0x42, 0x42, 0x42}}, Amount: amount},
		Height:  common.GetHeight(), GasPrice: price,
	}
	tx.GasUsage = tx.MinGasUsage()
	return k.signed(t, tx)
}

// unstake is an own unstake of amount (negative) from delegated account n.
func (k *r4Key) unstake(t *testing.T, n int, amount, nonce, price int64) transactionsDefinition.Transaction {
	t.Helper()
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1, Nonce: nonce},
		TxData:  transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(int16(n)), Amount: amount},
		Height:  common.GetHeight(), GasPrice: price,
	}
	tx.GasUsage = tx.MinGasUsage()
	return k.signed(t, tx)
}

// withdrawReward is a reward withdrawal of amount (negative) from the reward
// side (256+n) of k's staking entry in delegated account n.
func (k *r4Key) withdrawReward(t *testing.T, n int, amount, nonce, price int64) transactionsDefinition.Transaction {
	t.Helper()
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1, Nonce: nonce},
		TxData:  transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(int16(256 + n)), Amount: amount},
		Height:  common.GetHeight(), GasPrice: price,
	}
	tx.GasUsage = tx.MinGasUsage()
	return k.signed(t, tx)
}

// lock is a lock of amount (all locked, releasing release a block) paid by
// k into recipient's entry in delegated account n.
func (k *r4Key) lock(t *testing.T, recipient common.Address, n int, amount, release, nonce, price int64) transactionsDefinition.Transaction {
	t.Helper()
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1, Nonce: nonce},
		TxData: transactionsDefinition.TxData{Recipient: recipient, Amount: amount, LockedAmount: amount, ReleasePerBlock: release,
			DelegatedAccountForLocking: common.GetDelegatedAccountAddress(int16(n))},
		Height: common.GetHeight(), GasPrice: price,
	}
	tx.GasUsage = tx.MinGasUsage()
	return k.signed(t, tx)
}

func r4FeeAt(t *testing.T, price int64) int64 {
	t.Helper()
	tx := transactionsDefinition.Transaction{GasPrice: price}
	tx.GasUsage = tx.MinGasUsage()
	fee, err := tx.CalcFee()
	if err != nil {
		t.Fatal(err)
	}
	return fee
}

// r4Producer is a node that can produce on tip: own-nonce chain, a fresh
// pool, the transaction Merkle tree and the self-nonce link captured.
type r4Producer struct {
	c     *ownNonceChain
	tip   blocks.Block
	nonce transactionsDefinition.Transaction
	self  *frameReader
	seen  int
	// beforeTry runs before each try of ownCandidate; nil does nothing.
	beforeTry func()
}

func newR4Producer(t *testing.T) *r4Producer {
	t.Helper()
	c := withOwnNonceChain(t)
	for i := 0; i < 40; i++ { // past MinNumberOfBlocksInStake: the stake matured
		c.store()
	}
	savedTree := transactionsPool.GlobalMerkleTree
	transactionsPool.InitPermanentTrie()
	t.Cleanup(func() { transactionsPool.GlobalMerkleTree = savedTree })
	savedPool := transactionsPool.PoolsTx
	transactionsPool.PoolsTx = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 0)
	t.Cleanup(func() { transactionsPool.PoolsTx = savedPool })
	withSendLoops(t)
	p := &r4Producer{c: c, tip: c.stored[len(c.stored)-1]}
	p.nonce, _ = c.ownNonce()
	p.self = sendPath(t, tcpip.SelfNonceTopic, selfIPForOwnBlock)
	return p
}

// slot runs produceCandidate - the nonce handler's production step - until
// the producer holds a winning second and a block comes back on the
// self-nonce link, and returns that block and the wall time of the
// successful produceCandidate call. The tip never moves (the block is not
// applied), so every slot produces at the same height: the record of the
// last broadcast (one candidate per height, review F2) is cleared first.
func (p *r4Producer) slot(t *testing.T) (blocks.Block, time.Duration) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Minute)
	for time.Now().Before(deadline) {
		resetBroadcastForTest()
		start := time.Now()
		produceCandidate(p.nonce, p.tip, p.tip.GetHeader().Height+1)
		took := time.Since(start)
		got := p.self.waitBlocks(p.seen+1, 300*time.Millisecond)
		if len(got) > p.seen {
			p.seen = len(got)
			ok, m := message.CheckValidMessage(got[len(got)-1])
			if !ok {
				t.Fatal("the broadcast block message does not decode")
			}
			items := m.(message.TransactionsMessage).GetTransactionsBytes()[[2]byte{'N', 0}]
			if len(items) != 1 {
				t.Fatalf("block message carries %d blocks", len(items))
			}
			bl, err := (blocks.Block{}).GetFromBytes(items[0])
			if err != nil {
				t.Fatal(err)
			}
			return bl, took
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("the producer broadcast no block for two minutes")
	return blocks.Block{}, 0
}

func r4Lists(bl blocks.Block, h common.Hash) bool {
	for _, x := range bl.TransactionsHashes {
		if x == h {
			return true
		}
	}
	return false
}

func rpPooled(txs []transactionsDefinition.Transaction) int {
	n := 0
	for _, tx := range txs {
		if transactionsPool.PoolsTx.TransactionExists(tx.Hash.GetBytes()) {
			n++
		}
	}
	return n
}

// poolDirect adds txs to the main pool past admission, as a pool that
// admitted them before the tip changed holds them; it reports how many the
// pool took.
func poolDirect(txs []transactionsDefinition.Transaction) int {
	n := 0
	for _, tx := range txs {
		if transactionsPool.PoolsTx.AddTransaction(tx, tx.Hash) {
			n++
		}
	}
	return n
}

// R4-POOL-01: own unstakes that leave 0 < stake < MinOwnStake, TxSpend 0.
// Admission refuses them (C1); pooled past admission, the pool keeps one per
// position (C2) and the filter evicts it (C3): the first slot carries the
// honest transfer, never an empty block.
func TestResearchR4PoolProducerBelowMinimumUnstakes(t *testing.T) {
	p := newR4Producer(t)
	honest := r4NewSender(t, 1_000_000_000_000)
	attacker := r4NewSender(t, 0)
	const pos = 3
	account.SetStakingEntryForTest(pos, account.StakingEntry{Staker: attacker.addr.ByteValue, Stake: common.MinStakingUser, LastStakeHeight: 1})

	pay := honest.transfer(t, 5_000, 1, 15) // a web wallet's price (1..15)
	if err := transactionServices.AdmitLocalTransactions([]transactionsDefinition.Transaction{pay}); err != nil {
		t.Fatalf("honest transfer refused: %v", err)
	}
	fee := r4FeeAt(t, common.MaxGasPrice)
	var jam []transactionsDefinition.Transaction
	for i := 0; i < 8; i++ {
		jam = append(jam, attacker.unstake(t, pos, -fee, int64(i+1), common.MaxGasPrice))
	}
	for i, tx := range jam {
		if err := transactionServices.AdmitLocalTransactions([]transactionsDefinition.Transaction{tx}); err == nil {
			t.Errorf("admission took dust unstake %d", i)
		}
	}
	if n := poolDirect(jam); n > 1 {
		t.Errorf("the pool took %d own unstakes on one position past admission, want at most 1", n)
	}
	bl, took := p.slot(t)
	t.Logf("slot: block of %d tx(s), honest listed %v, took %v; unstakes still pooled %d", len(bl.TransactionsHashes), r4Lists(bl, pay.Hash), took, rpPooled(jam))
	if !r4Lists(bl, pay.Hash) {
		t.Errorf("R4-POOL-01: the slot's block (%d tx(s)) does not carry the honest transfer", len(bl.TransactionsHashes))
	}
	if n := rpPooled(jam); n != 0 {
		t.Errorf("the filter left %d dust unstake(s) pooled", n)
	}
}

// P01-5 (R2-KEYSEVM-01 residual): reward withdrawals each within the rewards
// but cumulatively above them. Admission pools one per reward account (C2);
// the slot carries the honest transfer.
func TestResearchR4PoolProducerExcessWithdrawalsHeldBack(t *testing.T) {
	p := newR4Producer(t)
	honest := r4NewSender(t, 1_000_000_000_000)
	attacker := r4NewSender(t, 0)
	const n = 4
	const price = int64(16)
	fee := r4FeeAt(t, price)
	account.SetStakingEntryForTest(n, account.StakingEntry{Staker: attacker.addr.ByteValue, Stake: common.MinStakingUser, Rewards: 3 * fee, LastStakeHeight: 1})

	pay := honest.transfer(t, 5_000, 1, 15)
	if err := transactionServices.AdmitLocalTransactions([]transactionsDefinition.Transaction{pay}); err != nil {
		t.Fatalf("honest transfer refused: %v", err)
	}
	var jam []transactionsDefinition.Transaction
	for i := 0; i < 6; i++ {
		jam = append(jam, attacker.withdrawReward(t, n, -2*fee, int64(i+1), price))
	}
	_ = transactionServices.AdmitLocalTransactions(jam)
	if got := rpPooled(jam); got != 1 {
		t.Errorf("%d of %d withdrawals from one reward account pooled, want 1", got, len(jam))
	}
	bl, _ := p.slot(t)
	if !r4Lists(bl, pay.Hash) {
		t.Errorf("the honest transfer was not included (block of %d tx(s))", len(bl.TransactionsHashes))
	}
}

// Control for the harness: without the attack the first slot includes the
// honest transfer.
func TestResearchR4PoolProducerControl(t *testing.T) {
	p := newR4Producer(t)
	honest := r4NewSender(t, 1_000_000_000_000)
	pay := honest.transfer(t, 5_000, 1, 15)
	if err := transactionServices.AdmitLocalTransactions([]transactionsDefinition.Transaction{pay}); err != nil {
		t.Fatalf("honest transfer refused: %v", err)
	}
	bl, took := p.slot(t)
	t.Logf("produced block at height %d with %d transaction(s), honest listed %v, took %v", bl.GetHeader().Height, len(bl.TransactionsHashes), r4Lists(bl, pay.Hash), took)
	if !r4Lists(bl, pay.Hash) {
		t.Fatal("harness: the honest transfer is not in the produced block")
	}
}

// The reservoir (review F6: the one-position shape is the C2 test): R dust
// unstakes from ONE balance-0 entry pooled past admission. At 731543a the
// filter kept one per candidate and held the rest, so R/2 slots in a row were
// empty. The position slot takes 1 of R (refuses R-1), the filter evicts it,
// and the first slot carries the honest transfer.
func TestResearchR4RefutePool01Reservoir(t *testing.T) {
	p := newR4Producer(t)
	honest := r4NewSender(t, 1_000_000_000_000)
	attacker := r4NewSender(t, 0)
	const pos = 3
	account.SetStakingEntryForTest(pos, account.StakingEntry{Staker: attacker.addr.ByteValue, Stake: common.MinStakingUser, LastStakeHeight: 1})

	pay := honest.transfer(t, 5_000, 1, 15)
	if err := transactionServices.AdmitLocalTransactions([]transactionsDefinition.Transaction{pay}); err != nil {
		t.Fatalf("honest transfer refused: %v", err)
	}
	fee := r4FeeAt(t, common.MaxGasPrice)
	const R = 20
	var jam []transactionsDefinition.Transaction
	for i := 0; i < R; i++ {
		jam = append(jam, attacker.unstake(t, pos, -fee-int64(i), int64(i+1), common.MaxGasPrice))
	}
	if took := poolDirect(jam); took != 1 {
		t.Errorf("the pool took %d of %d own unstakes on one position, want 1 (the slot refuses %d)", took, R, R-1)
	}
	bl, _ := p.slot(t)
	t.Logf("slot: block of %d tx(s), honest listed %v, unstakes left %d", len(bl.TransactionsHashes), r4Lists(bl, pay.Hash), rpPooled(jam))
	if !r4Lists(bl, pay.Hash) {
		t.Errorf("R4-POOL-01 (reservoir): the first slot's block (%d tx(s)) does not carry the honest transfer", len(bl.TransactionsHashes))
	}
}

// Sibling (D2): third-party locks below MinStakingUser. Admission refuses
// them (C1); pooled past admission, the filter evicts them all (C3) and the
// slot carries the honest transfer.
func TestResearchR4RefutePool01ThirdPartyLockDrain(t *testing.T) {
	p := newR4Producer(t)
	honest := r4NewSender(t, 1_000_000_000_000)
	attacker := r4NewSender(t, 1_000_000_000_000)
	victim := r4NewSender(t, 0)
	pay := honest.transfer(t, 5_000, 1, 15)
	if err := transactionServices.AdmitLocalTransactions([]transactionsDefinition.Transaction{pay}); err != nil {
		t.Fatalf("honest transfer refused: %v", err)
	}
	var small []transactionsDefinition.Transaction
	for i := 0; i < 5; i++ {
		small = append(small, attacker.lock(t, victim.addr, 3, 1, 1, int64(i+1), 16))
	}
	for i, tx := range small {
		if err := transactionServices.AdmitLocalTransactions([]transactionsDefinition.Transaction{tx}); err == nil {
			t.Errorf("admission took lock %d of 1 base unit", i)
		}
	}
	var big []transactionsDefinition.Transaction
	for i := 0; i < common.MaxForeignLocks+7; i++ {
		big = append(big, attacker.lock(t, victim.addr, 3, 1, 1, int64(100+i), 16))
	}
	poolDirect(big)
	bl, _ := p.slot(t)
	t.Logf("slot with %d locks pooled past admission: block of %d tx(s), honest listed %v, locks left %d",
		len(big), len(bl.TransactionsHashes), r4Lists(bl, pay.Hash), rpPooled(big))
	if !r4Lists(bl, pay.Hash) {
		t.Errorf("third-party locks below MinStakingUser emptied the slot (block of %d tx(s))", len(bl.TransactionsHashes))
	}
	if n := rpPooled(big); n != 0 {
		t.Errorf("the filter left %d lock(s) below MinStakingUser pooled", n)
	}
}
