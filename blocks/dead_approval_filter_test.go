package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// An approval whose multisig transaction is in neither the multisig pool,
// the main pool nor the candidate approves nothing at any later height (the
// main settled, expired or went with a rewind): the producer filter evicts
// it, as admission would refuse it. It used to be held back, uncharged and
// holding its signer's approval slot, until it aged out (R2-CONSENSUS-04).
// One whose main is still in the main pool waits there: the main may land
// first.
func TestFilterEvictsApprovalOfVanishedMain(t *testing.T) {
	defer account.TakeWriterForTest()()
	owner, signer, acc := multisigSetup(t)
	recipient := testAddress(0x74)
	hold := transactionsDefinition.RequiredHoldFee(transactionsDefinition.Transaction{TxData: transactionsDefinition.TxData{Recipient: recipient, Amount: 5}}, acc)
	main := paidTx(t, owner, recipient, 5, 1, hold, common.Hash{})
	approval := paidTx(t, signer, recipient, 0, 2, 0, main.Hash)
	pooled(t, main, approval)

	if kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{approval}, 100); len(kept) != 0 {
		t.Fatalf("an approval of a transaction not pending yet was offered to the block: got %d", len(kept))
	}
	if !transactionsPool.PoolsTx.HasTransaction(approval.Hash.GetBytes()) {
		t.Fatal("an approval whose transaction is still in the main pool was evicted")
	}

	transactionsPool.PoolsTx.RemoveTransactionByHash(main.Hash.GetBytes())
	if kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{approval}, 100); len(kept) != 0 {
		t.Fatalf("an approval of a vanished transaction was offered to the block: got %d", len(kept))
	}
	if transactionsPool.PoolsTx.HasTransaction(approval.Hash.GetBytes()) {
		t.Fatal("an approval whose transaction is in neither pool was held in the pool")
	}
}
