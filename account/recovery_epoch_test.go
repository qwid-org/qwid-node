package account

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// KEYS-12: the recovery bind epoch on the account - an appended record group
// (mask bit 5), absent while zero - and the rules that set it.

func epochTag(b byte) ([32]byte, [common.AddressLength]byte) {
	tag := [32]byte{b}
	return tag, common.RecoveryCommitmentOfTag(tag).ByteValue
}

// The new group's bytes, pinned: mask | 0x20, then commit(20) || height i64
// after every older group. An account that never started an epoch encodes as
// before (the frozen native vectors keep their bytes).
func TestRecoveryEpochGroupEncoding(t *testing.T) {
	common.SetConsensusRulesForTest(t, common.ConsensusRulesV2) // KEYS-12 is a v2 rule
	a := Account{Balance: 1, RecoveryCommit: c(1), RecoveryEpochCommit: c(1), RecoveryEpochHeight: 7}
	const pinned = "22" + "0100000000000000" + "0100000000000000000000000000000000000000" +
		"0100000000000000000000000000000000000000" + "0700000000000000"
	if got := hex.EncodeToString(EncodeAccount(a)); got != pinned {
		t.Fatalf("account with an epoch encodes to %s, want %s", got, pinned)
	}
	got, err := DecodeAccount([20]byte{}, EncodeAccount(a))
	if err != nil || got.RecoveryEpochCommit != a.RecoveryEpochCommit || got.RecoveryEpochHeight != 7 {
		t.Fatalf("round trip: %+v %v", got, err)
	}
	a.RecoveryEpochCommit, a.RecoveryEpochHeight = z(), 0
	if got := hex.EncodeToString(EncodeAccount(a)); got != "02"+"0100000000000000"+"0100000000000000000000000000000000000000" {
		t.Fatalf("account without an epoch encodes to %s", got)
	}
	// The group present with nothing in it, or a negative height, is refused.
	zeroGroup := append(append([]byte{0x20}, bb().i64(1).bytes()...), make([]byte, 28)...)
	if _, err := DecodeAccount([20]byte{}, zeroGroup); err == nil {
		t.Fatal("an all-zero epoch group decodes")
	}
	negative := bb().u8(0x20).i64(1).addr(1).i64(-1).bytes()
	if _, err := DecodeAccount([20]byte{}, negative); err == nil {
		t.Fatal("a negative epoch height decodes")
	}
}

// Check 6 of the reset brief: every record reader follows the new group - the
// ACCT/DETS reply (the explorer, saleBot, wallets and scanChain decode it with
// DecodeAccountReply / ReadReply) and the checkState record check.
func TestRecordReadersFollowRecoveryEpoch(t *testing.T) {
	common.SetConsensusRulesForTest(t, common.ConsensusRulesV2) // KEYS-12 is a v2 rule
	a := Account{Address: [20]byte{9}, Balance: 5, RecoveryCommit: c(2), RecoveryEpochCommit: c(2), RecoveryEpochHeight: 11}
	var got Account
	if err := got.ReadReply(EncodeAccountReply(a.Address, a, 3, 4)); err != nil {
		t.Fatal(err)
	}
	if got.RecoveryEpochCommit != a.RecoveryEpochCommit || got.RecoveryEpochHeight != 11 || got.Balance != 5 {
		t.Fatalf("the reply lost the epoch: %+v", got)
	}
	if err := NewNativeChecker(0, nil).CheckRecord(TypeAccount, a.Address[:], EncodeAccount(a)); err != nil {
		t.Fatalf("checkState refuses an account with an epoch: %v", err)
	}
}

func TestRecoveryEpochRules(t *testing.T) {
	common.SetConsensusRulesForTest(t, common.ConsensusRulesV2) // KEYS-12 is a v2 rule
	defer TakeWriterForTest()()

	ResetStateForTest()
	id := c(0x41)
	tag, commit := epochTag(1)
	SetAccountForTest(Account{Address: id, Balance: 1, RecoveryCommit: commit})
	W, X := common.RecoveryBindWindowBlocks, common.RecoveryBindExpiryBlocks

	// A tag that opens nothing of the identity's writes nothing.
	other, _ := epochTag(2)
	before, records := WritesForTest(), NativeRecordsForTest()
	if err := noteRecoveryEpoch(id, other, 100); err != nil {
		t.Fatal(err)
	}
	if err := noteRecoveryEpoch(c(0x42), tag, 100); err != nil { // no such account
		t.Fatal(err)
	}
	if WritesForTest() != before || !bytes.Equal(NativeRecordsForTest(), records) {
		t.Fatal("a bind that starts no epoch wrote to the state")
	}

	if err := noteRecoveryEpoch(id, tag, 100); err != nil {
		t.Fatal(err)
	}
	a := GetAccount(id, 100)
	if a.RecoveryEpochCommit != commit || a.RecoveryEpochHeight != 100 {
		t.Fatalf("the first bind for the commitment started no epoch: %+v", a)
	}
	// While it runs - until every bind of its window has expired - later
	// binds start none and write nothing.
	before = WritesForTest()
	for _, h := range []int64{101, 100 + W, 100 + W + X - 1} {
		if err := noteRecoveryEpoch(id, tag, h); err != nil {
			t.Fatal(err)
		}
	}
	if a := GetAccount(id, 0); a.RecoveryEpochHeight != 100 || WritesForTest() != before {
		t.Fatalf("a bind restarted a running epoch: %+v", a)
	}
	if !a.InRecoveryEpoch(commit, 100) || !a.InRecoveryEpoch(commit, 100+W-1) ||
		a.InRecoveryEpoch(commit, 99) || a.InRecoveryEpoch(commit, 100+W) || a.InRecoveryEpoch(other2(t), 100) {
		t.Fatal("window is not [epoch, epoch+W) of its own commitment")
	}
	if err := noteRecoveryEpoch(id, tag, 100+W+X); err != nil {
		t.Fatal(err)
	}
	if a := GetAccount(id, 0); a.RecoveryEpochHeight != 100+W+X {
		t.Fatalf("no new epoch once the old one's binds had expired: %+v", a)
	}

	// A pending commitment has no epoch until it is effective.
	tag3, commit3 := epochTag(3)
	if err := SetAccountCommitments(id, z(), commit3, 1000, false); err != nil {
		t.Fatal(err)
	}
	if err := noteRecoveryEpoch(id, tag3, 1000+D-1); err != nil {
		t.Fatal(err)
	}
	if a := GetAccount(id, 0); a.RecoveryEpochCommit == commit3 {
		t.Fatal("a pending commitment started an epoch")
	}
	if err := noteRecoveryEpoch(id, tag3, 1000+D); err != nil {
		t.Fatal(err)
	}
	if a := GetAccount(id, 0); a.RecoveryEpochCommit != commit3 || a.RecoveryEpochHeight != 1000+D {
		t.Fatalf("the matured commitment started no epoch: %+v", a)
	}

	// The reveal consumes the commitment and ends its epoch.
	if err := ConsumeAccountRecoveryCommit(id, c(4), 1000+D+400); err != nil {
		t.Fatal(err)
	}
	if a := GetAccount(id, 0); a.RecoveryEpochCommit != z() || a.RecoveryEpochHeight != 0 {
		t.Fatalf("the consumed commitment kept its epoch: %+v", a)
	}
}

func other2(t *testing.T) [common.AddressLength]byte {
	t.Helper()
	_, c := epochTag(2)
	return c
}
