package transactionServices

// Fix plan 01 (R4-POOL-01, R2-NETWORK-08), layer 1: pool admission refuses
// what the block check refuses (blocks.StakingRefusal) and pools one own
// staking operation per position. The reproducers of lanes r4-pool and
// r4-refute-pool01 (run 4, 731543a), with their setup Fatalf turned into the
// assertion of the layer that now refuses. The producer's own calls are
// copied as in the lanes: nonceService.poolCandidates' peek,
// blocks.AssembleCandidate and blocks.CheckBlockTransfers.

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// r3SetBalance stores a's balance, keeping the rest of its account.
func r3SetBalance(a common.Address, b int64) {
	acc := account.GetAccount(a.ByteValue, 0)
	acc.Balance = b
	account.SetAccountForTest(acc)
}

// r3Candidate is nonceService.poolCandidates followed by AssembleCandidate:
// the top MaxTransactionsPerBlock by price, the pooled reveals, the filter.
func r3Candidate(height int64) []transactionsDefinition.Transaction {
	txs := transactionsPool.PoolsTx.PeekTransactions(int(common.MaxTransactionsPerBlock), 0)
	seen := map[common.Hash]bool{}
	for _, tx := range txs {
		seen[tx.Hash] = true
	}
	for _, tx := range transactionsPool.PoolsTx.PeekRecoveryReveals() {
		if !seen[tx.Hash] {
			txs = append(txs, tx)
		}
	}
	return blocks.AssembleCandidate(txs, height)
}

func r3Has(txs []transactionsDefinition.Transaction, h common.Hash) bool {
	for _, tx := range txs {
		if tx.Hash == h {
			return true
		}
	}
	return false
}

func r3Parent(t *testing.T) blocks.Block {
	t.Helper()
	enc1, err := oqs.GenerateBytesFromParams(common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), common.IsPaused())
	if err != nil {
		t.Fatal(err)
	}
	enc2, err := oqs.GenerateBytesFromParams(common.SigName2(), common.PubKeyLength2(), common.PrivateKeyLength2(), common.SignatureLength2(), common.IsPaused2())
	if err != nil {
		t.Fatal(err)
	}
	return blocks.Block{BaseBlock: blocks.BaseBlock{
		BaseHeader: blocks.BaseHeader{Height: common.GetHeight(), Encryption1: enc1, Encryption2: enc2},
		Supply:     1_000_000_000_000,
	}}
}

// r3Attempt is one production attempt: the candidate, then the transfer
// check (CheckBlockTransfers, which purges what it refuses).
func r3Attempt(last blocks.Block) ([]transactionsDefinition.Transaction, error) {
	txs := r3Candidate(last.GetHeader().Height + 1)
	hashes := make([]common.Hash, 0, len(txs))
	for _, tx := range txs {
		hashes = append(hashes, tx.Hash)
	}
	s := blocks.NoAttestationSettlement(last)
	bl := blocks.Block{
		BaseBlock: blocks.BaseBlock{
			BaseHeader: blocks.BaseHeader{Height: last.GetHeader().Height + 1},
			Supply:     last.GetBlockSupply() + s.Minted,
		},
		TransactionsHashes: hashes,
	}
	_, _, err := blocks.CheckBlockTransfers(bl, last, nil, true, s)
	return txs, err
}

// r3Release is a negative-amount transaction to delegated account n at the
// highest gas price with amount -fee: fee+amount = 0, TxSpend 0.
func r3Release(t *testing.T, k m1Key, n int, nonce int64) transactionsDefinition.Transaction {
	t.Helper()
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1, Nonce: nonce},
		TxData:  transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(int16(n))},
		Height:  common.GetHeight(), GasPrice: common.MaxGasPrice, GasUsage: 30_000,
	}
	fee, err := tx.CalcFee()
	if err != nil {
		t.Fatal(err)
	}
	tx.TxData.Amount = -fee
	return k.signed(t, tx)
}

func r3Pooled(txs []transactionsDefinition.Transaction) int {
	n := 0
	for _, tx := range txs {
		if transactionsPool.PoolsTx.TransactionExists(tx.Hash.GetBytes()) {
			n++
		}
	}
	return n
}

// r4AtHeight moves the chain height past the stake pacing window.
func r4AtHeight(t *testing.T, h int64) {
	t.Helper()
	saved := common.GetHeight()
	common.SetHeight(h)
	t.Cleanup(func() { common.SetHeight(saved) })
}

// r4Unstake is an own unstake of amount (negative) from delegated account n.
func r4Unstake(t *testing.T, k m1Key, n int, amount, nonce, price int64) transactionsDefinition.Transaction {
	t.Helper()
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1, Nonce: nonce},
		TxData:  transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(int16(n)), Amount: amount},
		Height:  common.GetHeight(), GasPrice: price,
	}
	tx.GasUsage = tx.MinGasUsage()
	return k.signed(t, tx)
}

// r4Lock is k's lock of amount (all of it locked, releasing release a
// block) into recipient's entry in delegated account n.
func r4Lock(t *testing.T, k m1Key, recipient common.Address, n int, amount, release, nonce, price int64) transactionsDefinition.Transaction {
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

func r4Fee(t *testing.T, price int64) int64 {
	t.Helper()
	tx := transactionsDefinition.Transaction{GasPrice: price}
	tx.GasUsage = tx.MinGasUsage()
	fee, err := tx.CalcFee()
	if err != nil {
		t.Fatal(err)
	}
	return fee
}

func rpTransfer(t *testing.T, k m1Key, nonce, price int64) transactionsDefinition.Transaction {
	t.Helper()
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1, Nonce: nonce},
		TxData:  transactionsDefinition.TxData{Recipient: admitAddr(0x42), Amount: 5},
		Height:  common.GetHeight(), GasPrice: price,
	}
	tx.GasUsage = tx.MinGasUsage()
	return k.signed(t, tx)
}

// wantRefusedState admits each transaction alone and requires refusedState:
// the block check refuses it on the tip, so the pool must not take it.
func wantRefusedState(t *testing.T, what string, txs ...transactionsDefinition.Transaction) {
	t.Helper()
	for i, tx := range txs {
		if a := admitToPool(tx, nil); a != refusedState {
			t.Errorf("%s %d: admission answered %q, want the state refusal", what, i, a)
		}
	}
	if n := r3Pooled(txs); n != 0 {
		t.Errorf("%s: %d pooled", what, n)
	}
}

// wantHonestBlock admits an honest transfer and requires the producer's
// first candidate to carry it and pass the block check.
func wantHonestBlock(t *testing.T, honest m1Key) {
	t.Helper()
	pay := honest.signed(t, m1Transfer(honest.addr, 5, 1))
	if err := AdmitLocalTransactions([]transactionsDefinition.Transaction{pay}); err != nil {
		t.Fatalf("honest transfer refused: %v", err)
	}
	cand, err := r3Attempt(r3Parent(t))
	if err != nil || !r3Has(cand, pay.Hash) {
		t.Errorf("the first candidate (%d txs, honest included %v) is refused: %v", len(cand), r3Has(cand, pay.Hash), err)
	}
}

// R4-POOL-01 (D1): an own unstake of -fee from an entry staked at exactly
// MinStakingUser leaves dust; the check refuses it ("not enough staked
// balance"), so admission must.
func TestResearchR4PoolUnstakeBelowMinimumParity(t *testing.T) {
	attacker := m1NewKey(t)
	honest := m1NewKey(t)
	m1Fund(t, []common.Address{attacker.addr, honest.addr})
	attacker.register(t)
	honest.register(t)
	r4AtHeight(t, 100)
	account.ResetStakingForTest()
	account.SetStakingEntryForTest(3, account.StakingEntry{Staker: attacker.addr.ByteValue, Stake: common.MinStakingUser, LastStakeHeight: 1})
	r3SetBalance(attacker.addr, 0)

	fee := r4Fee(t, common.MaxGasPrice)
	var jam []transactionsDefinition.Transaction
	for i := 0; i < 6; i++ {
		jam = append(jam, r4Unstake(t, attacker, 3, -fee, int64(i+1), common.MaxGasPrice))
	}
	wantRefusedState(t, "dust unstake", jam...)
	wantHonestBlock(t, honest)
}

// R4-POOL-01 (D2): locks of 1 base unit - paid into another staker's entry,
// and into the sender's own - are below MinStakingUser; the check refuses
// them, so admission must.
func TestResearchR4PoolSmallThirdPartyLockParity(t *testing.T) {
	attacker := m1NewKey(t)
	victim := m1NewKey(t)
	honest := m1NewKey(t)
	m1Fund(t, []common.Address{attacker.addr, victim.addr, honest.addr})
	attacker.register(t)
	victim.register(t)
	honest.register(t)
	r4AtHeight(t, 100)
	account.ResetStakingForTest()

	var locks []transactionsDefinition.Transaction
	for i := 0; i < 3; i++ {
		locks = append(locks, r4Lock(t, attacker, victim.addr, 3, 1, 1, int64(i+1), 16))
	}
	wantRefusedState(t, "third-party lock of 1", locks...)
	wantRefusedState(t, "own lock of 1", r4Lock(t, attacker, attacker.addr, 3, 1, 1, 9, 16))
	wantHonestBlock(t, honest)
}

// R4-POOL-01 by gossip: the dust unstakes of one frame are refused at
// admission, the peer is not charged (state, not intrinsic), and the same
// frame re-sent pools nothing.
func TestResearchR4RefutePool01GossipFreeAndRecycled(t *testing.T) {
	attacker := m1NewKey(t)
	honest := m1NewKey(t)
	m1Fund(t, []common.Address{attacker.addr, honest.addr})
	attacker.register(t)
	honest.register(t)
	r4AtHeight(t, 100)
	account.ResetStakingForTest()
	account.SetStakingEntryForTest(3, account.StakingEntry{Staker: attacker.addr.ByteValue, Stake: common.MinStakingUser, LastStakeHeight: 1})
	r3SetBalance(attacker.addr, 0)
	charges := 0
	saved := penalizeSource
	penalizeSource = func([4]byte) { charges++ }
	t.Cleanup(func() { penalizeSource = saved })

	fee := r4Fee(t, common.MaxGasPrice)
	var jam []transactionsDefinition.Transaction
	for i := 0; i < 4; i++ {
		jam = append(jam, r4Unstake(t, attacker, 3, -fee, int64(i+1), common.MaxGasPrice))
	}
	frame := m1Gossip(t, tcpip.TransactionTopic, jam...)
	peer := [4]byte{198, 51, 100, 77}
	OnMessage(peer, frame)
	if n := r3Pooled(jam); n != 0 {
		t.Errorf("gossip pooled %d of %d dust unstakes", n, len(jam))
	}
	OnMessage(peer, frame) // the same bytes again
	if n := r3Pooled(jam); n != 0 {
		t.Errorf("the re-sent frame pooled %d of %d dust unstakes", n, len(jam))
	}
	if charges != 0 {
		t.Errorf("the relaying peer was charged %d time(s) for a state refusal", charges)
	}
	wantHonestBlock(t, honest)
}

// The full-pool guard: zero-spend MaxGasPrice unstakes on ONE position. Dust
// ones are refused (C1); valid ones pool one per position (C2). Either way
// the honest transfers are admitted.
func TestResearchR4RefutePool01PoolFill(t *testing.T) {
	for _, tc := range []struct {
		name  string
		stake int64
		want  int
	}{{"dust", common.MinStakingUser, 0}, {"valid", 100 * common.MinStakingUser, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			attacker := m1NewKey(t)
			honest := m1NewKey(t)
			m1Fund(t, []common.Address{attacker.addr, honest.addr})
			attacker.register(t)
			honest.register(t)
			r4AtHeight(t, 100)
			account.ResetStakingForTest()
			account.SetStakingEntryForTest(3, account.StakingEntry{Staker: attacker.addr.ByteValue, Stake: tc.stake, LastStakeHeight: 1})
			r3SetBalance(attacker.addr, 0)
			const capacity = 16
			saved := transactionsPool.PoolsTx
			transactionsPool.PoolsTx = transactionsPool.NewTransactionPool(capacity, 0)
			t.Cleanup(func() { transactionsPool.PoolsTx = saved })

			fee := r4Fee(t, common.MaxGasPrice)
			admittedN := 0
			for i := 0; i < capacity; i++ {
				tx := r4Unstake(t, attacker, 3, -fee-int64(i), int64(i+1), common.MaxGasPrice)
				if admitToPool(tx, nil) == admitted {
					admittedN++
				}
			}
			if admittedN != tc.want {
				t.Errorf("%s: %d of %d zero-spend unstakes on one position admitted, want %d", tc.name, admittedN, capacity, tc.want)
			}
			for i, price := range []int64{15, common.MaxGasPrice} {
				if err := AdmitLocalTransactions([]transactionsDefinition.Transaction{rpTransfer(t, honest, int64(i+1), price)}); err != nil {
					t.Errorf("honest transfer at gas price %d refused: %v", price, err)
				}
			}
		})
	}
}

// R2-NETWORK-08 without refill: unstakes of -fee from an opened account that
// holds and stakes nothing are refused at admission. (This shape was already
// refused at 731543a by StakeChangeRefusal; review F6 - not a C1 regression
// test, kept as the admission-layer assertion.)
func TestResearchR3PoolFreeUnstakesNoRefill(t *testing.T) {
	attacker := m1NewKey(t)
	honest := m1NewKey(t)
	m1Fund(t, []common.Address{attacker.addr, honest.addr})
	account.ResetStakingForTest()
	attacker.register(t)
	honest.register(t)
	r3SetBalance(attacker.addr, 0)

	var unstakes []transactionsDefinition.Transaction
	for i := 0; i < 20; i++ {
		unstakes = append(unstakes, r3Release(t, attacker, 1, int64(i+1)))
	}
	wantRefusedState(t, "unstake without an entry", unstakes...)
	wantHonestBlock(t, honest)
}
