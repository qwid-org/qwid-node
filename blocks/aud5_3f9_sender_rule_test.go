package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

func TestSenderKnownIncludesReleaseFromOwnDelegatedAccount(t *testing.T) {
	t.Cleanup(account.SnapshotStateForTest())
	account.ResetStateForTest()
	for i := 1; i <= 100; i++ {
		a := testAddress(byte(i))
		if i%2 == 0 {
			account.SetAccountForTest(account.Account{Address: a.ByteValue, Balance: 1})
		}
		if i%3 == 0 {
			account.SetStakingEntryForTest(7, account.StakingEntry{Staker: a.ByteValue, Stake: 50})
		}
		stored := account.AccountStored(a.ByteValue)
		if stored != (i%2 == 0) || account.SenderKnown(a.ByteValue, 0) != stored || account.SenderKnown(a.ByteValue, 8) != stored || account.SenderKnown(a.ByteValue, 7) != (stored || i%3 == 0) {
			t.Fatalf("address %d: stored %v", i, stored)
		}
	}
}

func TestEscrowAbsentSenderSettlesLikeZeroBalance(t *testing.T) {
	defer account.TakeWriterForTest()()

	withBalanceTestDB(t)
	t.Cleanup(account.SnapshotStateForTest())
	for _, amount := range []int64{0, 100} {
		for _, stored := range []bool{false, true} {
			withFreshHeldPools(t)
			account.ResetStateForTest()
			sender := testAddress(40)
			if stored {
				account.SetAccountForTest(account.Account{Address: sender.ByteValue, RecoveryCommit: [common.AddressLength]byte{1}})
			}
			tx, _ := state04Pair(t, sender, amount)
			if !transactionsPool.AddEscrowTransaction(tx) {
				t.Fatal("could not queue transfer")
			}
			if err := ProcessTransactionsEscrow(120, 0, nil); err != nil {
				t.Fatal(err)
			}
			if transactionsPool.PoolTxEscrow.TransactionExists(tx.Hash.GetBytes()) || account.GetBalance(tx.TxData.Recipient.ByteValue) != 0 {
				t.Fatalf("amount %d, stored %v: queue or balance differs", amount, stored)
			}
			if got := account.AccountStored(tx.TxData.Recipient.ByteValue); got {
				t.Fatalf("amount %d, stored %v: recipient exists %v", amount, stored, got)
			}
		}
	}
}
