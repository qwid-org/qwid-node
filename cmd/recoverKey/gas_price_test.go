package main

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// Audit 2026-12-05 KEYS-12: the reveal goes at gas price 100 by default; the
// flag takes any price a node admits.
func TestRevealGasPriceFlag(t *testing.T) {
	if common.RecoveryRevealGasPrice != 100 {
		t.Fatalf("default reveal gas price %d, want 100", common.RecoveryRevealGasPrice)
	}
	for _, p := range []int64{1, common.RecoveryRevealGasPrice, common.MaxGasPrice} {
		if err := checkGasPrice("-gas-price", p); err != nil {
			t.Fatalf("gas price %d refused: %v", p, err)
		}
	}
	for _, p := range []int64{0, -1, common.MaxGasPrice + 1} {
		if checkGasPrice("-gas-price", p) == nil {
			t.Fatalf("gas price %d accepted", p)
		}
	}
}

// A reveal runs no EVM, so it declares the validation floor (MinGasUsage):
// at gas price 100 a Falcon reveal costs about 0.126 QWD, not ten times that.
func TestRevealDeclaresTheFloor(t *testing.T) {
	tx := newTx(common.Address{}, common.RecoveryRevealAddress, make([]byte, common.RecoveryRevealOptDataLength), common.PubKey{})
	if tx.GasUsageEstimate() != tx.MinGasUsage() {
		t.Fatalf("a reveal declares %d gas, its floor is %d", tx.GasUsageEstimate(), tx.MinGasUsage())
	}
}
