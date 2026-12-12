package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// A cancellation whose escrow target has matured can never become valid again:
// validateEscrowCancellation rejects it once height reaches the maturity point,
// and height only ever increases. CheckBlockTransfers then fails the whole
// block, the producer logs and returns, and the transaction stays in the pool —
// so the next block is assembled from the same set and fails identically. The
// chain stops producing blocks permanently. Observed on mainnet-candidate at
// block 139793: "invalid escrow cancellation: escrow transaction has already
// matured", repeating every block interval.

func cancellationFixture(t *testing.T, targetHeight, delay int64) (transactionsDefinition.Transaction, common.Address) {
	t.Helper()
	initTestAccounts()
	transactionsPool.PoolTxEscrow = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 1)
	transactionsPool.PoolsTx = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 0)

	var owner common.Address
	owner.ByteValue[0] = 1
	// Not the address of reward account 256 (01 00 ... 00), which the block
	// check and, since fix plan 01 C3, the producer filter judge as staking.
	owner.ByteValue[19] = 0x77
	account.SetAccountForTest(account.Account{
		Address:          owner.ByteValue,
		Balance:          1_000_000,
		TransactionDelay: delay,
	})

	var targetHash common.Hash
	targetBytes := make([]byte, common.HashLength)
	targetBytes[0] = 99
	targetHash.Set(targetBytes)
	target := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{Sender: owner},
		Hash:    targetHash,
		Height:  targetHeight,
	}
	if !transactionsPool.PoolTxEscrow.AddTransaction(target, targetHash) {
		t.Fatal("failed to add escrow target")
	}

	var cancelHash common.Hash
	cancelBytes := make([]byte, common.HashLength)
	cancelBytes[0] = 77
	cancelHash.Set(cancelBytes)
	cancel := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{Sender: owner},
		TxData: transactionsDefinition.TxData{
			Recipient: owner,
			OptData:   transactionsDefinition.CancellationOptData(targetHash),
		},
		Hash: cancelHash,
	}
	if !transactionsPool.PoolsTx.AddTransaction(cancel, cancelHash) {
		t.Fatal("failed to add cancellation to the main pool")
	}
	return cancel, owner
}

func TestFilterUnbuildableKeepsValidOne(t *testing.T) {
	cancel, _ := cancellationFixture(t, 100, 20) // matures at 120

	kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{cancel}, 119)

	if len(kept) != 1 {
		t.Fatalf("a cancellation one block before maturity was dropped: got %d", len(kept))
	}
	if !transactionsPool.PoolsTx.HasTransaction(cancel.Hash.GetBytes()) {
		t.Error("a still-valid cancellation was evicted from the pool")
	}
}

func TestFilterUnbuildableEvictsMaturedOne(t *testing.T) {
	cancel, _ := cancellationFixture(t, 100, 20) // matures at 120

	kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{cancel}, 120)

	if len(kept) != 0 {
		t.Fatalf("a matured cancellation was still offered to the block: got %d", len(kept))
	}
	// It can never pass again, so leaving it in the pool would re-poison every
	// subsequent block — that is exactly the stall this guards against.
	if transactionsPool.PoolsTx.HasTransaction(cancel.Hash.GetBytes()) {
		t.Error("a permanently invalid cancellation was left in the pool")
	}
}

// A cancellation whose target is no longer in the escrow pool can never
// apply again: admission took it only with the target pending, and the
// target left (settled, cancelled) for good but by a rewind. Held back, it
// sat in the pool uncharged until it aged out, a day later; one owner could
// fill the pool with cancellations of one target (R2-CONSENSUS-03).
func TestFilterUnbuildableEvictsCancellationOfAbsentTarget(t *testing.T) {
	cancel, _ := cancellationFixture(t, 100, 20)
	transactionsPool.PoolTxEscrow = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 1)

	kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{cancel}, 110)

	if len(kept) != 0 {
		t.Fatalf("a cancellation of an absent target was offered to the block: got %d", len(kept))
	}
	if transactionsPool.PoolsTx.HasTransaction(cancel.Hash.GetBytes()) {
		t.Error("a cancellation whose target left the escrow pool was held in the pool")
	}
}

// Two cancellations of one pending target in a candidate: the first is
// taken, the second waits pooled - the first may still not land.
func TestFilterUnbuildableHoldsSecondCancellationOfOneTarget(t *testing.T) {
	cancel, _ := cancellationFixture(t, 100, 20)
	second := cancel
	second.Hash[1] = 0x78
	second.TxParam.Nonce = 2
	if !transactionsPool.PoolsTx.AddTransaction(second, second.Hash) {
		t.Fatal("failed to add the second cancellation")
	}

	kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{cancel, second}, 110)

	if len(kept) != 1 || kept[0].Hash != cancel.Hash {
		t.Fatalf("want the first cancellation alone, got %d", len(kept))
	}
	if !transactionsPool.PoolsTx.HasTransaction(second.Hash.GetBytes()) {
		t.Error("the second cancellation of a pending target was evicted, not held")
	}
}

// Ordinary transactions must pass through untouched.
func TestFilterUnbuildableIgnoresNonCancellations(t *testing.T) {
	_, owner := cancellationFixture(t, 100, 20)
	// From a plain account: the owner's escrow would hold a transfer
	// (it then owes the hold fee).
	var payer common.Address
	payer.ByteValue[19] = 0x78
	account.SetAccountForTest(account.Account{Address: payer.ByteValue, Balance: 1_000_000})

	plain := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{Sender: payer},
		TxData:  transactionsDefinition.TxData{Recipient: owner, Amount: 5},
	}

	kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{plain}, 500)

	if len(kept) != 1 {
		t.Fatalf("a plain transaction was dropped: got %d", len(kept))
	}
}
