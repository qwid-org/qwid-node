package blocks

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

func auditLock(t *testing.T, sender, recipient common.Address, optData []byte, nonce int64) transactionsDefinition.Transaction {
	t.Helper()
	amount := common.MinStakingUser
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender, SendingTime: 1, Nonce: nonce},
		TxData: transactionsDefinition.TxData{Recipient: recipient, Amount: amount, LockedAmount: amount, OptData: optData,
			ReleasePerBlock: account.MinLockRelease(amount), DelegatedAccountForLocking: common.GetDelegatedAccountAddress(1)},
		Height: 100, GasPrice: 1,
	}
	tx.GasUsage = tx.MinGasUsage()
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	return tx
}

// Audit 2026-12-19 round 4 (E1): a lock paid into ANOTHER address's stake has
// an ordinary recipient, so with OptData the EVM stage ran it as a contract
// call and moved its amount to the recipient, and the native stage then
// staked the amount and debited the sender again. The block check counts the
// amount once: with a balance under twice the amount the block failed on
// application on every node, at no cost to the sender. An own lock keeps its
// OptData (the operator flag); a third-party lock has no use for it.
func TestLockDataRefusalNamesOnlyThirdPartyLocksWithOptData(t *testing.T) {
	a, b := testAddress(0xa1), testAddress(0xa2)
	if err := LockDataRefusal(auditLock(t, a, b, []byte{1}, 1)); err == nil {
		t.Error("a third-party lock carrying OptData was not refused")
	}
	if err := LockDataRefusal(auditLock(t, a, b, nil, 2)); err != nil {
		t.Errorf("a third-party lock without OptData was refused: %v", err)
	}
	if err := LockDataRefusal(auditLock(t, a, a, []byte{1}, 3)); err != nil {
		t.Errorf("an own lock with the operator flag was refused: %v", err)
	}
	plain := auditLock(t, a, b, []byte{1}, 4)
	plain.TxData.LockedAmount, plain.TxData.ReleasePerBlock = 0, 0
	if err := LockDataRefusal(plain); err != nil {
		t.Errorf("a transaction that is no lock was refused: %v", err)
	}
}

func TestPoolAndFilterRefuseAThirdPartyLockWithOptData(t *testing.T) {
	defer account.TakeWriterForTest()()
	k, _ := stakingFixture(t)
	bad := auditLock(t, k.addr, testAddress(0xa2), []byte{1}, 1)

	if err := PoolStateRefusal(bad, 101); !errors.Is(err, transactionsDefinition.ErrLockCarriesData) {
		t.Errorf("pool admission's state rule answered %v for a third-party lock carrying OptData, want ErrLockCarriesData", err)
	}
	pooled(t, bad)
	kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{bad}, 101)
	if len(kept) != 0 {
		t.Fatal("the producer filter kept a third-party lock carrying OptData: its block fails on application")
	}
	if transactionsPool.PoolsTx.HasTransaction(bad.Hash.GetBytes()) {
		t.Error("the lock stayed pooled; it can never be built into a block")
	}
}
