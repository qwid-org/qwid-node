package handlers

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/keyactions"
)

// Audit 2026-12-05 KEYS-12: the web UI sends a reveal at
// common.RecoveryRevealGasPrice; a bind at the wallets' default price
// (fix plan 02, G7; it was a random 1..15).
func TestRecoveryRevealGasPrice(t *testing.T) {
	for i := 0; i < 50; i++ {
		if p := recoveryGasPrice(common.RecoveryRevealAddress); p != common.RecoveryRevealGasPrice {
			t.Fatalf("reveal sent at gas price %d, want %d", p, common.RecoveryRevealGasPrice)
		}
		if p := recoveryGasPrice(common.RecoveryBindAddress); p != keyactions.DefaultGasPrice {
			t.Fatalf("bind sent at gas price %d, want %d", p, keyactions.DefaultGasPrice)
		}
	}
}
