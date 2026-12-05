package handlers

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// Audit 2026-12-05 KEYS-12: the web UI sends a reveal at
// common.RecoveryRevealGasPrice, a bind still at a random low price.
func TestRecoveryRevealGasPrice(t *testing.T) {
	for i := 0; i < 50; i++ {
		if p := recoveryGasPrice(common.RecoveryRevealAddress); p != common.RecoveryRevealGasPrice {
			t.Fatalf("reveal sent at gas price %d, want %d", p, common.RecoveryRevealGasPrice)
		}
		if p := recoveryGasPrice(common.RecoveryBindAddress); p < 1 || p > 15 {
			t.Fatalf("bind sent at gas price %d, want 1..15", p)
		}
	}
}
