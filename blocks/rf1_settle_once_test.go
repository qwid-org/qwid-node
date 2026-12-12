package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// RF-1, RF-13 (protocol 3F-4): a multisig transaction's group is the
// transaction and the entries naming its FULL hash; it settles or is voided
// once, and the whole group leaves the multisig pool then. An approval that
// finds nothing pending pays its fee and does nothing; nothing is reloaded
// from the transaction archive.

// applyApproval is block application's two steps for one approval at height.
func applyApproval(t *testing.T, ap transactionsDefinition.Transaction, height int64) {
	t.Helper()
	if err := processTransactionAfter(ap, height, 0, &Block{}); err != nil {
		t.Fatalf("approval %x: %v", ap.Hash.GetBytes()[:8], err)
	}
	if err := ProcessTransactionsMultiSign(ap, height, nil); err != nil {
		t.Fatalf("approval %x: settlement: %v", ap.Hash.GetBytes()[:8], err)
	}
}

func multiSigPooled(t *testing.T, h common.Hash) bool {
	t.Helper()
	mem := transactionsPool.PoolTxMultiSign.HasTransaction(h.GetBytes())
	db, err := database.MainDB.IsKey(append(append([]byte{}, common.MultiSignPoolDBPrefix[:]...), h.GetBytes()...))
	if err != nil {
		t.Fatal(err)
	}
	if mem != db {
		t.Fatalf("%x: pooled in memory %v, in the database %v", h.GetBytes()[:8], mem, db)
	}
	return mem
}

func voidRecord(t *testing.T, h common.Hash) []byte {
	t.Helper()
	v, _, err := database.MainDB.GetOptional(append(append([]byte{}, common.VoidedTxDBPrefix[:]...), h.GetBytes()...))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// The owner cannot pay: the approval that completes the count voids the
// transfer, which leaves the pool with its approvals; the hold is paid back
// once. The next approval in the same block finds nothing pending and
// revives nothing - the transfer stayed in the archive (TT) and used to be
// put back in the pool, pending again with its signers' slots free.
func TestSurplusApprovalAfterVoidRevivesNothing(t *testing.T) {
	defer account.TakeWriterForTest()()
	signers := []common.Address{testAddress(0x61), testAddress(0x62), testAddress(0x63)}
	main, approvals := approvalThresholdSetup(t, 2, signers, 2_000_000_000) // the owner holds 10^9
	if err := main.StoreToDBPoolTx(common.TransactionDBPrefix[:]); err != nil {
		t.Fatal(err)
	}
	if !transactionsPool.AddMultiSignTransaction(main) {
		t.Fatal("could not pool the multisig transaction")
	}
	acc := account.GetAccount(thresholdOwner.ByteValue, 0)
	before := balanceOf(t, thresholdOwner)
	takeHoldRefunds()

	const height = 101
	for _, ap := range approvals {
		applyApproval(t, ap, height)
	}

	refund := transactionsDefinition.MultiSigHoldSlots(acc) *
		(common.HoldFee(common.MaxTransactionInMultiSigPool) - common.HoldFee(height-main.Height))
	if got := takeHoldRefunds(); got != refund {
		t.Errorf("hold refunds %d, want one refund of %d", got, refund)
	}
	if got := balanceOf(t, thresholdOwner); got != before+refund {
		t.Errorf("owner balance %d, want %d (the refund, no debit)", got, before+refund)
	}
	if multiSigPooled(t, main.Hash) {
		t.Error("the voided transfer is pending again after a later approval")
	}
	for i, ap := range approvals {
		if multiSigPooled(t, ap.Hash) {
			t.Errorf("approval %d is still in the multisig pool", i+1)
		}
	}
	if got, want := voidRecord(t, main.Hash), common.VoidedRecord(height, common.VoidedExpired); string(got) != string(want) {
		t.Errorf("void record of the transfer %x, want %x", got, want)
	}
}

// k of n, one approval at a time in one block: pending until the k-th
// approval, settled by it - one debit, one credit, one refund - and the
// approvals after it do nothing. 1-of-n and k-of-k settle as before.
func TestMultiSigSettlesOnTheThresholdApprovalOnly(t *testing.T) {
	defer account.TakeWriterForTest()()
	signers := []common.Address{testAddress(0x61), testAddress(0x62), testAddress(0x63)}
	recipient := testAddress(0x74)
	const amount, height = 5_000_000, 101
	for _, k := range []int{1, 2, 3} {
		main, approvals := approvalThresholdSetup(t, k, signers, amount)
		if !transactionsPool.AddMultiSignTransaction(main) {
			t.Fatal("could not pool the multisig transaction")
		}
		acc := account.GetAccount(thresholdOwner.ByteValue, 0)
		owner0, recipient0 := balanceOf(t, thresholdOwner), balanceOf(t, recipient)
		takeHoldRefunds()
		refund := transactionsDefinition.MultiSigHoldSlots(acc) *
			(common.HoldFee(common.MaxTransactionInMultiSigPool) - common.HoldFee(height-main.Height))
		for i, ap := range approvals {
			applyApproval(t, ap, height)
			settled := i+1 >= k
			if multiSigPooled(t, main.Hash) == settled {
				t.Fatalf("%d of %d after approval %d: pending %v, want %v", k, len(signers), i+1, !settled, !settled)
			}
			wantOwner, wantRecipient := owner0, recipient0
			if settled {
				wantOwner, wantRecipient = owner0-amount+refund, recipient0+amount
			}
			if o, r := balanceOf(t, thresholdOwner), balanceOf(t, recipient); o != wantOwner || r != wantRecipient {
				t.Fatalf("%d of %d after approval %d: owner %d recipient %d, want %d and %d", k, len(signers), i+1, o, r, wantOwner, wantRecipient)
			}
		}
		if got := takeHoldRefunds(); got != refund {
			t.Fatalf("%d of %d: hold refunds %d, want one of %d", k, len(signers), got, refund)
		}
		for i, ap := range approvals {
			if multiSigPooled(t, ap.Hash) {
				t.Fatalf("%d of %d: approval %d is still in the multisig pool", k, len(signers), i+1)
			}
		}
		if v := voidRecord(t, main.Hash); v != nil {
			t.Fatalf("%d of %d: the settled transfer has a void record %x", k, len(signers), v)
		}
	}
}

// collidingMain is a further transfer of the threshold owner to the same
// recipient whose hash shares its first 8 bytes - the multisig pool's key -
// with main's. Crafted in the test: in a block, an approval must name a
// pending transfer by its full hash, so this needs a second pending
// transfer ground to the same 8 bytes.
func collidingMain(t *testing.T, main transactionsDefinition.Transaction, height int64) transactionsDefinition.Transaction {
	t.Helper()
	acc := account.GetAccount(thresholdOwner.ByteValue, 0)
	other := feePaidTx(t, thresholdOwner, main.TxData.Recipient, main.TxData.Amount+2, common.Hash{}, 0x70)
	other.Height = height
	if err := transactionsDefinition.ApplyHoldFee(&other, transactionsDefinition.RequiredHoldFee(other, acc)); err != nil {
		t.Fatal(err)
	}
	if err := other.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	copy(other.Hash[:8], main.Hash[:8])
	if other.Hash == main.Hash {
		t.Fatal("setup: the crafted hash equals the original")
	}
	return other
}

// Two groups whose hashes share the pool's 8-byte key count, settle, expire
// and leave apart. Before, each read every entry under the key: the other
// group's approvals counted (here they settled B on one approval of its
// own), and an approval that found nothing - or one of an expired transfer -
// removed (and voided) the other group too.
func TestMultiSigGroupIsTheFullHash(t *testing.T) {
	defer account.TakeWriterForTest()()
	signers := []common.Address{testAddress(0x61), testAddress(0x62), testAddress(0x63)}
	const height = 101

	setup := func(t *testing.T) (a, b, aApproval transactionsDefinition.Transaction) {
		t.Helper()
		a, approvals := approvalThresholdSetup(t, 2, signers, 5)
		b = collidingMain(t, a, 100)
		for _, tx := range []transactionsDefinition.Transaction{a, approvals[0], b} {
			if !transactionsPool.AddMultiSignTransaction(tx) {
				t.Fatalf("could not pool %x", tx.Hash.GetBytes()[:8])
			}
		}
		return a, b, approvals[0]
	}
	untouched := func(t *testing.T, txs ...transactionsDefinition.Transaction) {
		t.Helper()
		for _, tx := range txs {
			if !multiSigPooled(t, tx.Hash) {
				t.Errorf("%x of the other group left the pool", tx.Hash.GetBytes()[:8])
			}
			if v := voidRecord(t, tx.Hash); len(v) != 0 {
				t.Errorf("%x of the other group was voided: %x", tx.Hash.GetBytes()[:8], v)
			}
		}
	}

	t.Run("count and settle", func(t *testing.T) {
		a, b, aApproval := setup(t)
		key := common.GetInt64FromByte(b.Hash.GetBytes())
		if n, _ := CountMultiSignApprovals(b, transactionsPool.PoolTxMultiSign.PeekTransactions(common.MaxTransactionInPool, key)); n != 0 {
			t.Errorf("B has %d approvals counted, want 0 (A's approval counted for B)", n)
		}
		recipient := balanceOf(t, b.TxData.Recipient)
		applyApproval(t, feePaidTx(t, signers[1], b.TxData.Recipient, 0, b.Hash, 0x72), height)
		if !multiSigPooled(t, b.Hash) || balanceOf(t, b.TxData.Recipient) != recipient {
			t.Errorf("B settled on one approval of its own: pending %v, recipient credited %d",
				multiSigPooled(t, b.Hash), balanceOf(t, b.TxData.Recipient)-recipient)
		}
		untouched(t, a, aApproval)
	})

	t.Run("an approval of nothing", func(t *testing.T) {
		a, _, aApproval := setup(t)
		var stray common.Hash
		copy(stray[:8], a.Hash[:8])
		for i := 8; i < common.HashLength; i++ {
			stray[i] = 0xEE
		}
		applyApproval(t, feePaidTx(t, signers[1], a.TxData.Recipient, 0, stray, 0x73), height)
		untouched(t, a, aApproval)
	})

	t.Run("an approval of an expired transfer", func(t *testing.T) {
		a, b, aApproval := setup(t)
		bApproval := feePaidTx(t, signers[1], b.TxData.Recipient, 0, b.Hash, 0x74)
		applyApproval(t, bApproval, 100+common.MaxTransactionInMultiSigPool+1)
		for _, tx := range []transactionsDefinition.Transaction{b, bApproval} {
			if multiSigPooled(t, tx.Hash) || len(voidRecord(t, tx.Hash)) == 0 {
				t.Errorf("%x of the expired group: pooled %v, void record %x", tx.Hash.GetBytes()[:8], multiSigPooled(t, tx.Hash), voidRecord(t, tx.Hash))
			}
		}
		untouched(t, a, aApproval)
	})
}
