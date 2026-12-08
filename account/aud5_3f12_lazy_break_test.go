package account

import (
	"bytes"
	"github.com/qwid-org/qwid-node/common"
	"testing"
)

func TestVoidedGroupStaysInBytesUntilN2(t *testing.T) {
	t.Cleanup(SnapshotStateForTest())
	ResetStateForTest()
	addr := [20]byte{91}
	a := Account{Address: addr, Balance: 9, RecoveryPendingCommit: [20]byte{42}, RecoveryPendingHeight: 12, PendingTransactionDelay: 7, PolicyPendingHeight: 12}
	SetAccountForTest(a)
	before := bytes.Clone(nativeAccounts.rows[TypeAccount][string(addr[:])])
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
	if !bytes.Equal(before, nativeAccounts.rows[TypeAccount][string(addr[:])]) {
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
	t.Cleanup(SnapshotStateForTest())
	ResetStateForTest()
	a := Account{Balance: 1, RecoveryPendingCommit: [20]byte{19}, RecoveryPendingHeight: 3}
	for _, i := range []byte{1, 2} {
		a.Address = [20]byte{i}
		SetAccountForTest(a)
	}
	RecordSchemeBreak(4)
	before := AccountsSnapshotBytesForTest()
	if err := SetAccountCommitments([20]byte{1}, [20]byte{}, [20]byte{}, 5, true); err != nil {
		t.Fatal(err)
	}
	x, y := [20]byte{1}, [20]byte{2}
	if !bytes.Equal(EncodeAccount(GetAccount(x, 5)), EncodeAccount(GetAccount(y, 5))) {
		t.Fatal("normalised accounts differ after commitment operation")
	}
	if bytes.Equal(nativeAccounts.rows[TypeAccount][string(x[:])], nativeAccounts.rows[TypeAccount][string(y[:])]) {
		t.Fatal("commitment operation retained voided group")
	}
	rows, err := decodeAccountSnapshot(before)
	if err != nil {
		t.Fatal(err)
	}
	var restored accountFamily
	restored.install(rows)
	if restored.normalised(x, 5).HasCommitments() {
		t.Fatal("snapshot lost scheme break")
	}
}
