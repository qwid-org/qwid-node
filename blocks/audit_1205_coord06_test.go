package blocks

import (
	"math"
	"testing"

	"github.com/qwid-org/qwid-node/common"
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
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, spend, stake)...), last, nil, true); err == nil {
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
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, tx)...), last, nil, true); err == nil {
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
