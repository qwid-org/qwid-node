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
		if err := checkGasPrice(p); err != nil {
			t.Fatalf("gas price %d refused: %v", p, err)
		}
	}
	for _, p := range []int64{0, -1, common.MaxGasPrice + 1} {
		if checkGasPrice(p) == nil {
			t.Fatalf("gas price %d accepted", p)
		}
	}
}
