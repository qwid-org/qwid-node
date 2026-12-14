package account

import (
	"bytes"
	"github.com/qwid-org/qwid-node/common"
	"testing"
)

func TestVoidedGroupStaysInBytesUntilN2(t *testing.T) {
	defer TakeWriterForTest()()

	t.Cleanup(SnapshotStateForTest())
	ResetStateForTest()
	addr := [common.AddressLength]byte{91}
	a := Account{Address: addr, Balance: 9, RecoveryPendingCommit: [common.AddressLength]byte{42}, RecoveryPendingHeight: 12, PendingTransactionDelay: 7, PolicyPendingHeight: 12}
	SetAccountForTest(a)
	before := bytes.Clone(nativeAccounts.read(TypeAccount, string(addr[:])))
	RecordSchemeBreak(20)
	writes := WritesForTest()
	RecordSchemeBreak(20)
	if writes != WritesForTest() {
		t.Fatal("duplicate break wrote a record")
	}
	if got := GetAccount(addr, 20); got.HasPendingPolicy() || got.HasCommitments() {
		t.Fatalf("voided groups still visible: %+v", got)
	}
	SetBalance(addr, 15)
	SetBalance(addr, 9)
	if !bytes.Equal(before, nativeAccounts.read(TypeAccount, string(addr[:]))) {
		t.Fatal("balance write discarded voided groups")
	}
	if PromoteDuePolicies(12+common.RecoveryCommitMaturityBlocks-1) != 0 {
		t.Fatal("voided policy promoted")
	}
	raw, _ := nativeAccounts.account(addr)
	if raw.HasPendingPolicy() || raw.HasCommitments() {
		t.Fatal("due cleanup left voided groups in record")
	}
}

func TestNormalisedAccountBytesAfterWrite(t *testing.T) {
	defer TakeWriterForTest()()

	t.Cleanup(SnapshotStateForTest())
	ResetStateForTest()
	a := Account{Balance: 1, RecoveryPendingCommit: [common.AddressLength]byte{19}, RecoveryPendingHeight: 3}
	for _, i := range []byte{1, 2} {
		a.Address = [common.AddressLength]byte{i}
		SetAccountForTest(a)
	}
	RecordSchemeBreak(4)
	restore := SnapshotStateForTest()
	if err := SetAccountCommitments([common.AddressLength]byte{1}, [common.AddressLength]byte{}, [common.AddressLength]byte{}, 5, true); err != nil {
		t.Fatal(err)
	}
	x, y := [common.AddressLength]byte{1}, [common.AddressLength]byte{2}
	if !bytes.Equal(EncodeAccount(GetAccount(x, 5)), EncodeAccount(GetAccount(y, 5))) {
		t.Fatal("normalised accounts differ after commitment operation")
	}
	if bytes.Equal(nativeAccounts.read(TypeAccount, string(x[:])), nativeAccounts.read(TypeAccount, string(y[:]))) {
		t.Fatal("commitment operation retained voided group")
	}
	restore()
	if GetAccount(x, 5).HasCommitments() {
		t.Fatal("snapshot lost scheme break")
	}
}
