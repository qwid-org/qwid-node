package stateDB

import (
	"bytes"
	"math/big"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

func TestViewWritesNoNativeRecord(t *testing.T) {
	defer account.TakeWriterForTest()()

	t.Cleanup(account.SnapshotStateForTest())
	initNativeAccounts()
	sa := CreateStateDB()
	a, b := addr(19), addr(20)
	account.SetBalance(a.ByteValue, 30)
	snapshot, writes := account.AccountsSnapshotBytesForTest(), account.WritesForTest()
	sa.BeginView()
	base := sa.Snapshot()
	sa.SubBalance(a, big.NewInt(9))
	sa.AddBalance(b, big.NewInt(9))
	if sa.GetBalance(a).Int64() != 21 || sa.GetBalance(b).Int64() != 9 {
		t.Fatal("view has wrong private balances")
	}
	inner := sa.Snapshot()
	sa.AddBalance(b, big.NewInt(3))
	sa.RevertToSnapshot(inner)
	if sa.GetBalance(b).Int64() != 9 {
		t.Fatal("inner revert lost prior balance override")
	}
	sa.RevertToSnapshot(base)
	sa.EndView()
	if writes != account.WritesForTest() || !bytes.Equal(snapshot, account.AccountsSnapshotBytesForTest()) {
		t.Fatal("view changed native records")
	}
	if sa.GetBalance(a).Int64() != 30 || account.AccountStored(b.ByteValue) {
		t.Fatal("view balance survived EndView")
	}
}

func TestRevertRestoresExactBytes(t *testing.T) {
	defer account.TakeWriterForTest()()

	t.Cleanup(account.SnapshotStateForTest())
	initNativeAccounts()
	sa := CreateStateDB()
	a, b := addr(11), addr(12)
	account.SetAccountForTest(account.Account{Address: a.ByteValue, Balance: 30, RecoveryPendingHeight: 2, RecoveryPendingCommit: [common.AddressLength]byte{6}})
	account.RecordSchemeBreak(3)
	initial := account.AccountsSnapshotBytesForTest()
	snap := sa.Snapshot()
	sa.SubBalance(a, big.NewInt(9))
	sa.AddBalance(b, big.NewInt(9))
	if !account.AccountStored(b.ByteValue) {
		t.Fatal("credit failed to create account")
	}
	sa.RevertToSnapshot(snap)
	if account.AccountStored(b.ByteValue) || !bytes.Equal(initial, account.AccountsSnapshotBytesForTest()) {
		t.Fatal("revert changed account records or totals")
	}
}
