package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Audit 2026-12-05 STATE-02 / STATE-03 (check/apply parity): two transactions
// of one block that each pass the block check against the parent's state, but
// the second fails when applied after the first. The block check and the
// producer filter must judge the second against what the first leaves.

const state02Rewards = 1_000_000_000 // 10 QWD of staking rewards

// rewardsFixture is a staker of delegated account 1 holding state02Rewards of
// unwithdrawn rewards, with a parent at height 99.
func rewardsFixture(t *testing.T) (stageBKey, Block) {
	defer account.TakeWriterForTest()()

	t.Helper()
	k := registeredStageBKey(t)
	initTestStaking()
	fundWith(k.addr, 5*common.MinStakingUser)
	if err := account.Stake(k.addr.ByteValue, 1, common.MinStakingUser, 40, 1, false); err != nil {
		t.Fatal(err)
	}
	if err := account.CreditReward(1, k.addr.ByteValue, state02Rewards, 50); err != nil {
		t.Fatal(err)
	}
	return k, parentAt(t, 99)
}

func TestTwoWithdrawalsOverdrawingRewardsRefusedByCheck(t *testing.T) {
	k, last := rewardsFixture(t)
	rewards := common.GetDelegatedAccountAddress(256 + 1)
	a := signedTx(t, k, rewards, -state02Rewards*3/4, 99, 1)
	b := signedTx(t, k, rewards, -state02Rewards*3/4, 99, 2)
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, a)...), last, nil, true, NoAttestationSettlement(last)); err != nil {
		t.Fatalf("a single withdrawal within the rewards was refused: %v", err)
	}
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, a, b)...), last, nil, true, NoAttestationSettlement(last)); err == nil {
		t.Fatal("two withdrawals overdrawing the rewards passed the check; the second fails when applied")
	}
	kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{a, b}, 100)
	if len(kept) != 1 || kept[0].Hash != a.Hash {
		t.Fatalf("the producer filter kept %d transactions, want only the first withdrawal", len(kept))
	}
}

func TestTwoWithdrawalsWithinRewardsAccepted(t *testing.T) {
	defer account.TakeWriterForTest()()

	k, last := rewardsFixture(t)
	rewards := common.GetDelegatedAccountAddress(256 + 1)
	a := signedTx(t, k, rewards, -state02Rewards/2, 99, 1)
	b := signedTx(t, k, rewards, -state02Rewards/2, 99, 2)
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, a, b)...), last, nil, true, NoAttestationSettlement(last)); err != nil {
		t.Fatalf("two withdrawals whose sum fits the rewards were refused: %v", err)
	}
	if kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{a, b}, 100); len(kept) != 2 {
		t.Fatalf("the producer filter kept %d of two withdrawals within the rewards", len(kept))
	}
	for _, tx := range []transactionsDefinition.Transaction{a, b} {
		if err := ProcessTransaction(tx, 100, 1); err != nil {
			t.Fatalf("applying a withdrawal within the rewards failed: %v", err)
		}
	}
	if got := account.GetStakingEntry(1, k.addr.ByteValue).Rewards; got != 0 {
		t.Fatalf("rewards left after withdrawing all of them: %d", got)
	}
}

// escrowCancellationFixture makes k an escrow account with two transfers
// pending in the escrow pool, and returns their hashes.
func escrowCancellationFixture(t *testing.T, k stageBKey) (common.Hash, common.Hash) {
	t.Helper()
	fundWith(k.addr, 1_000_000_000)
	acc := account.GetAccount(k.addr.ByteValue, 0)
	acc.TransactionDelay = 50
	account.SetAccountForTest(acc)
	savedEscrow, savedMain := transactionsPool.PoolTxEscrow, transactionsPool.PoolsTx
	t.Cleanup(func() { transactionsPool.PoolTxEscrow, transactionsPool.PoolsTx = savedEscrow, savedMain })
	transactionsPool.PoolTxEscrow = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 1)
	transactionsPool.PoolsTx = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 0)
	targets := [2]common.Hash{}
	for i := range targets {
		b := make([]byte, common.HashLength)
		b[0] = byte(0xE0 + i)
		targets[i].Set(b)
		target := transactionsDefinition.Transaction{
			TxParam: transactionsDefinition.TxParam{Sender: k.addr},
			Hash:    targets[i],
			Height:  95,
		}
		if !transactionsPool.PoolTxEscrow.AddTransaction(target, targets[i]) {
			t.Fatal("failed to add escrow target")
		}
	}
	return targets[0], targets[1]
}

func signedCancellation(t *testing.T, k stageBKey, target common.Hash, nonce int64) transactionsDefinition.Transaction {
	t.Helper()
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1, Nonce: nonce},
		TxData:  transactionsDefinition.TxData{Recipient: k.addr, OptData: transactionsDefinition.CancellationOptData(target)},
		Height:  99, GasPrice: 1, GasUsage: 100000,
	}
	k.sign(t, &tx)
	return tx
}

func TestTwoCancellationsOfOneEscrowRefusedByCheck(t *testing.T) {
	k := registeredStageBKey(t)
	target, _ := escrowCancellationFixture(t, k)
	last := parentAt(t, 99)
	a := signedCancellation(t, k, target, 1)
	b := signedCancellation(t, k, target, 2)
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, a)...), last, nil, true, NoAttestationSettlement(last)); err != nil {
		t.Fatalf("a single cancellation was refused: %v", err)
	}
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, a, b)...), last, nil, true, NoAttestationSettlement(last)); err == nil {
		t.Fatal("two cancellations of one escrow transfer passed the check; the second fails when applied")
	}
	kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{a, b}, 100)
	if len(kept) != 1 || kept[0].Hash != a.Hash {
		t.Fatalf("the producer filter kept %d transactions, want only the first cancellation", len(kept))
	}
	if !transactionsPool.PoolsTx.HasTransaction(b.Hash.GetBytes()) {
		t.Error("the producer filter evicted the second cancellation; it is only held back")
	}
}

func TestCancellationsOfTwoEscrowsAccepted(t *testing.T) {
	defer account.TakeWriterForTest()()

	k := registeredStageBKey(t)
	first, second := escrowCancellationFixture(t, k)
	last := parentAt(t, 99)
	a := signedCancellation(t, k, first, 1)
	b := signedCancellation(t, k, second, 2)
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, a, b)...), last, nil, true, NoAttestationSettlement(last)); err != nil {
		t.Fatalf("cancellations of two different escrow transfers were refused: %v", err)
	}
	if kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{a, b}, 100); len(kept) != 2 {
		t.Fatalf("the producer filter kept %d of two cancellations of different targets", len(kept))
	}
	for _, tx := range []transactionsDefinition.Transaction{a, b} {
		if err := ProcessTransaction(tx, 100, 1); err != nil {
			t.Fatalf("applying a cancellation of a pending transfer failed: %v", err)
		}
	}
}
