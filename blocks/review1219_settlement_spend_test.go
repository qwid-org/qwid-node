package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Review 2026-12-19 (M1): an approval that settles a pending multisig transfer
// debits its owner in the middle of the block (ProcessTransactionsMultiSign).
// The producer filter judged a later transaction of the owner against the
// tip balance alone, so the candidate held both; the transaction then failed
// on application ("insufficient funds") and the block was invalid on every
// node, the producer's included. The filter counts the settlement as the
// owner's spend: the later transaction waits pooled.
func TestFilterCountsASettlingApprovalAsItsOwnersSpend(t *testing.T) {
	defer account.TakeWriterForTest()()
	signer := testAddress(0x61)
	// The pending transfer takes all but 1,000 base units of the owner
	// (fund gives every test account 1,000,000,000).
	main, approvals := approvalThresholdSetup(t, 1, []common.Address{signer}, 1_000_000_000-1000)
	if b := account.GetAccount(thresholdOwner.ByteValue, 0).Balance; b != 1_000_000_000 {
		t.Fatalf("owner holds %d, the test assumes 1,000,000,000", b)
	}
	if !transactionsPool.AddMultiSignTransaction(main) {
		t.Fatal("could not pool the multisig transaction")
	}
	acc := account.GetAccount(thresholdOwner.ByteValue, 0)
	next := feePaidTx(t, thresholdOwner, testAddress(0x75), 5, common.Hash{}, 0x70)
	if err := transactionsDefinition.ApplyHoldFee(&next, transactionsDefinition.RequiredHoldFee(next, acc)); err != nil {
		t.Fatal(err)
	}
	if err := next.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	if spend, _ := transactionsPool.TxSpend(next); spend <= 1000 {
		t.Fatalf("the owner's next transaction spends %d, the test needs more than what settlement leaves", spend)
	}
	pooled(t, approvals[0], next)

	kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{approvals[0], next}, 101)
	if approvalsIn(kept) != 1 {
		t.Fatalf("the settling approval was not kept: %d kept", len(kept))
	}
	for _, tx := range kept {
		if tx.Hash == next.Hash {
			t.Fatal("the owner's transaction was kept after the approval that settles its account's transfer: the block would fail on application")
		}
	}
	if !transactionsPool.PoolsTx.HasTransaction(next.Hash.GetBytes()) {
		t.Fatal("the owner's transaction was evicted; it should wait pooled")
	}
}
