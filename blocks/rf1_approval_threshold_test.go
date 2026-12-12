package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// RF-1: the producer includes the approvals of a multisig transaction up to
// its account's threshold, counted as settlement counts them; the rest wait
// in the main pool, and leave once the transaction has (R2-CONSENSUS-04).
// The block check is unchanged.

// approvalThresholdSetup makes owner a required-of-len(signers) multisig
// account and returns its pending transfer of amount (not pooled anywhere
// yet) and the signers' approvals of it, one each.
func approvalThresholdSetup(t *testing.T, required int, signers []common.Address, amount int64) (transactionsDefinition.Transaction, []transactionsDefinition.Transaction) {
	t.Helper()
	logger.InitLogger()
	t.Cleanup(logger.CloseLogger)
	withBalanceTestDB(t)
	owner, outsider := thresholdOwner, testAddress(0x6f)
	fund(append([]common.Address{owner, outsider}, signers...)...)
	withFreshHeldPools(t)
	acc := account.GetAccount(owner.ByteValue, 0)
	acc.MultiSignNumber = uint8(required)
	for _, s := range signers {
		acc.MultiSignAddresses = append(acc.MultiSignAddresses, s.ByteValue)
	}
	account.SetAccountForTest(acc)

	recipient := testAddress(0x74)
	main := feePaidTx(t, owner, recipient, amount, common.Hash{}, 0x60)
	if err := transactionsDefinition.ApplyHoldFee(&main, transactionsDefinition.RequiredHoldFee(main, acc)); err != nil {
		t.Fatal(err)
	}
	if err := main.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	approvals := make([]transactionsDefinition.Transaction, len(signers))
	for i, s := range signers {
		approvals[i] = feePaidTx(t, s, recipient, 0, main.Hash, byte(0x61+i))
	}
	return main, approvals
}

// feePaidTx is transferTx paying the minimum fee (the filter does not check
// signatures).
func feePaidTx(t *testing.T, sender, recipient common.Address, amount int64, multiSignTx common.Hash, marker byte) transactionsDefinition.Transaction {
	t.Helper()
	tx := transferTx(t, sender, recipient, amount, multiSignTx, marker)
	tx.GasUsage = tx.MinGasUsage()
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	return tx
}

var thresholdOwner = testAddress(0x60)

func approvalsIn(txs []transactionsDefinition.Transaction) (n int) {
	for _, tx := range txs {
		if tx.IsApproval() {
			n++
		}
	}
	return n
}

// A 2-of-3 account whose three signers all approve at once: the candidate
// carries two approvals, the third waits pooled and leaves once the
// transaction is no longer pending. Whether the transaction is already in the
// multisig pool or earlier in the same candidate.
func TestProducerIncludesApprovalsUpToThreshold(t *testing.T) {
	defer account.TakeWriterForTest()()
	signers := []common.Address{testAddress(0x61), testAddress(0x62), testAddress(0x63)}

	t.Run("transaction pending in the multisig pool", func(t *testing.T) {
		main, approvals := approvalThresholdSetup(t, 2, signers, 5)
		if !transactionsPool.AddMultiSignTransaction(main) {
			t.Fatal("could not pool the multisig transaction")
		}
		pooled(t, approvals...)

		kept := FilterUnbuildableTransactions(append([]transactionsDefinition.Transaction(nil), approvals...), 101)
		if got := approvalsIn(kept); got != 2 {
			t.Fatalf("a 2-of-3 transaction with three pooled approvals: the candidate carries %d approvals, want 2", got)
		}
		if !transactionsPool.PoolsTx.HasTransaction(approvals[2].Hash.GetBytes()) {
			t.Fatal("the approval beyond the threshold left the main pool; it should wait there")
		}

		// The transaction settles and leaves the multisig pool: the approval
		// that waited approves nothing any more and is evicted.
		transactionsPool.RemoveMultiSignTransaction(main.Hash.GetBytes())
		if kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{approvals[2]}, 102); len(kept) != 0 {
			t.Fatalf("an approval of a settled transaction was offered to the block: got %d", len(kept))
		}
		if transactionsPool.PoolsTx.HasTransaction(approvals[2].Hash.GetBytes()) {
			t.Fatal("an approval of a settled transaction stayed in the main pool")
		}
	})

	t.Run("transaction earlier in the candidate", func(t *testing.T) {
		main, approvals := approvalThresholdSetup(t, 2, signers, 5)
		pooled(t, append([]transactionsDefinition.Transaction{main}, approvals...)...)

		kept := FilterUnbuildableTransactions(append([]transactionsDefinition.Transaction{main}, approvals...), 101)
		if len(kept) == 0 || kept[0].Hash != main.Hash {
			t.Fatalf("the multisig transaction was not kept: %d kept", len(kept))
		}
		if got := approvalsIn(kept); got != 2 {
			t.Fatalf("a 2-of-3 transaction and three approvals in one candidate: the candidate carries %d approvals, want 2", got)
		}
		if !transactionsPool.PoolsTx.HasTransaction(approvals[2].Hash.GetBytes()) {
			t.Fatal("the approval beyond the threshold left the main pool; it should wait there")
		}
	})
}

// A pooled entry that settlement does not count - an approval by an address
// that is no signer, a signer's second approval - holds back no approval the
// threshold still needs. A 3-of-4 account with signer 1's approval and both
// such entries pooled: the candidate carries signers 2 and 3, the approvals
// that reach the threshold, and signer 4 waits.
func TestApprovalThresholdCountsOnlyApprovalsThatCount(t *testing.T) {
	defer account.TakeWriterForTest()()
	signers := []common.Address{testAddress(0x61), testAddress(0x62), testAddress(0x63), testAddress(0x64)}
	main, approvals := approvalThresholdSetup(t, 3, signers, 5)

	outsider := feePaidTx(t, testAddress(0x6f), main.TxData.Recipient, 0, main.Hash, 0x6f)
	second := feePaidTx(t, signers[0], main.TxData.Recipient, 0, main.Hash, 0x70)
	for _, tx := range []transactionsDefinition.Transaction{main, approvals[0], outsider, second} {
		if !transactionsPool.AddMultiSignTransaction(tx) {
			t.Fatalf("could not pool %x in the multisig pool", tx.Hash.GetBytes()[:8])
		}
	}
	if n, _ := CountMultiSignApprovals(main, transactionsPool.PoolTxMultiSign.PeekTransactions(common.MaxTransactionInPool, common.GetInt64FromByte(main.Hash.GetBytes()))); n != 1 {
		t.Fatalf("setup: settlement counts %d pooled approvals, want 1", n)
	}
	candidate := approvals[1:]
	pooled(t, candidate...)

	kept := FilterUnbuildableTransactions(append([]transactionsDefinition.Transaction(nil), candidate...), 101)
	if got := approvalsIn(kept); got != 2 {
		t.Fatalf("a 3-of-4 transaction with one counted approval pooled: the candidate carries %d approvals, want 2 (signers 2 and 3)", got)
	}
	for _, tx := range kept {
		if tx.Hash == approvals[3].Hash {
			t.Fatal("the candidate carries signer 4's approval, beyond the threshold")
		}
	}
	if !transactionsPool.PoolsTx.HasTransaction(approvals[3].Hash.GetBytes()) {
		t.Fatal("the approval beyond the threshold left the main pool; it should wait there")
	}
}

// Settlement counts the transaction itself when it is shaped as an approval
// of its own signer: an account that names itself among its signers and
// sends a transfer of nothing. The producer counts it too, whether the
// transaction is in the multisig pool or earlier in the candidate: of a
// 2-of-3 account (itself and two signers) with both other signers' approvals
// pooled, the candidate carries one.
func TestApprovalThresholdCountsTheTransactionItself(t *testing.T) {
	defer account.TakeWriterForTest()()
	signers := []common.Address{thresholdOwner, testAddress(0x62), testAddress(0x63)}

	for _, c := range []struct {
		name        string
		inCandidate bool
	}{{"transaction pending in the multisig pool", false}, {"transaction earlier in the candidate", true}} {
		t.Run(c.name, func(t *testing.T) {
			main, approvals := approvalThresholdSetup(t, 2, signers, 0)
			txs := append([]transactionsDefinition.Transaction(nil), approvals[1:]...)
			if c.inCandidate {
				txs = append([]transactionsDefinition.Transaction{main}, txs...)
			} else if !transactionsPool.AddMultiSignTransaction(main) {
				t.Fatal("could not pool the multisig transaction")
			}
			if n, _ := CountMultiSignApprovals(main, []transactionsDefinition.Transaction{main}); n != 1 {
				t.Fatalf("setup: settlement counts the transaction as %d approvals, want 1", n)
			}
			pooled(t, txs...)

			kept := FilterUnbuildableTransactions(txs, 101)
			if got := approvalsIn(kept); got != 1 {
				t.Fatalf("a 2-of-3 transaction that counts as its own approval: the candidate carries %d approvals, want 1", got)
			}
		})
	}
}
