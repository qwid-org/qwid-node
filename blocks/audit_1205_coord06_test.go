package blocks

import (
	"math"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Audit 2026-12-05 COORD-06: transaction amounts are bounded by the total
// supply, so fee+amount cannot wrap in the block check's running balance.

// A sender holding 10 QWD spends everything, then stakes MaxInt64 in the same
// block. Unbounded, fee+amount of the stake wrapped negative, the running
// balance check passed, and applying the block credited the sender ~2^63 base
// units liquid plus a MaxInt64 stake.
func TestSpendThenMaxStakeCreatesNoCoins(t *testing.T) {
	k := registeredStageBKey(t)
	initTestStaking()
	const balance = 1_000_000_000 // 10 QWD
	fundWith(k.addr, balance)
	last := parentAt(t, 99)
	spend := signedTx(t, k, testAddress(0x93), balance-100_000, 99, 1) // fee 100_000 leaves 0
	stake := signedTx(t, k, common.GetDelegatedAccountAddress(1), math.MaxInt64, 99, 2)
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, spend, stake)...), last, nil, true, NoAttestationSettlement(last)); err == nil {
		t.Fatal("the block check accepted a spend of the whole balance followed by a stake of MaxInt64")
	}
}

// A transfer of MaxInt64 with a fee above the balance passed the block check
// (fee+amount wrapped) and failed on apply: every candidate carrying it was
// lost, at no cost to the sender.
func TestMaxInt64TransferRefusedByBlockCheck(t *testing.T) {
	k := registeredStageBKey(t)
	fundWith(k.addr, 50_000)
	last := parentAt(t, 99)
	tx := signedTx(t, k, testAddress(0x94), math.MaxInt64, 99, 1) // fee 100_000
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, tx)...), last, nil, true, NoAttestationSettlement(last)); err == nil {
		t.Fatal("the block check accepted a transfer of MaxInt64 from a balance of 50_000")
	}
}

// Verify bounds |Amount| by MaxTotalSupply; the boundary itself still
// verifies, for a transfer and for an unstake.
func TestVerifyBoundsAmountBySupply(t *testing.T) {
	k := registeredStageBKey(t)
	fund(k.addr)
	del := common.GetDelegatedAccountAddress(1)
	cases := []struct {
		name      string
		recipient common.Address
		amount    int64
		want      bool
	}{
		{"transfer of MaxTotalSupply", testAddress(0x95), common.MaxTotalSupply, true},
		{"transfer of MaxTotalSupply+1", testAddress(0x95), common.MaxTotalSupply + 1, false},
		{"transfer of MaxInt64", testAddress(0x95), math.MaxInt64, false},
		{"stake of MaxInt64", del, math.MaxInt64, false},
		{"unstake of MaxTotalSupply", del, -common.MaxTotalSupply, true},
		{"unstake of MaxTotalSupply+1", del, -common.MaxTotalSupply - 1, false},
		{"unstake of MinInt64", del, math.MinInt64, false},
		{"withdrawal of MinInt64", common.GetDelegatedAccountAddress(256 + 1), math.MinInt64, false},
	}
	for i, c := range cases {
		tx := signedTx(t, k, c.recipient, c.amount, common.GetHeight(), int64(i+1))
		if got := verifyNow(tx); got != c.want {
			t.Errorf("%s: Verify = %v, want %v", c.name, got, c.want)
		}
	}
}

// signedLockFieldsTx is a transfer of 5 base units from k carrying the given
// locking fields, signed with k's registered key.
func signedLockFieldsTx(t *testing.T, k stageBKey, locked, release, nonce int64) transactionsDefinition.Transaction {
	t.Helper()
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1, Nonce: nonce},
		TxData: transactionsDefinition.TxData{Recipient: testAddress(0x96), Amount: 5,
			LockedAmount: locked, ReleasePerBlock: release},
		Height: common.GetHeight(), GasPrice: 1, GasUsage: 100000,
	}
	k.sign(t, &tx)
	return tx
}

// AUD5-FINAL (review Important 2): the supply bound covers LockedAmount, also
// when the field is otherwise ignored (LockedAmount <= 0), with Amount in
// range.
func TestLockedAmountOutOfRangeRefused(t *testing.T) {
	k := registeredStageBKey(t)
	fund(k.addr)
	if !verifyNow(signedLockFieldsTx(t, k, 0, 0, 1)) {
		t.Fatal("control: a plain in-range transfer does not verify")
	}
	for i, locked := range []int64{math.MinInt64, -common.MaxTotalSupply - 1, common.MaxTotalSupply + 1, math.MaxInt64} {
		if verifyNow(signedLockFieldsTx(t, k, locked, 0, int64(i+2))) {
			t.Errorf("LockedAmount %d beyond the supply verified", locked)
		}
	}
}

// AUD5-FINAL (review Important 2): the supply bound covers ReleasePerBlock,
// also with LockedAmount = 0 (the field is then ignored by application).
func TestReleasePerBlockOutOfRangeRefused(t *testing.T) {
	k := registeredStageBKey(t)
	fund(k.addr)
	if !verifyNow(signedLockFieldsTx(t, k, 0, 0, 1)) {
		t.Fatal("control: a plain in-range transfer does not verify")
	}
	for i, release := range []int64{math.MaxInt64, common.MaxTotalSupply + 1, -common.MaxTotalSupply - 1, math.MinInt64} {
		if verifyNow(signedLockFieldsTx(t, k, 0, release, int64(i+2))) {
			t.Errorf("ReleasePerBlock %d beyond the supply verified", release)
		}
	}
}
