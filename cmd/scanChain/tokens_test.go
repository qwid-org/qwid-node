package main

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
)

// TestRegisteredBefore (stage 2D): "registered before the block at h" is
// RegHeight <= h-1, read from the tip registry once.
func TestRegisteredBefore(t *testing.T) {
	token, other := addr(1), addr(2)
	tokens := map[[20]byte]stateDB.TokenInfo{token.ByteValue: {Name: "T", Symbols: "T", RegHeight: 7}}
	for _, c := range []struct {
		contract common.Address
		height   int64
		want     bool
	}{
		{token, 7, false}, // registered by the block at 7 itself
		{token, 8, true},
		{token, 100, true},
		{token, 0, false},
		{other, 100, false},
	} {
		if got := registeredBefore(tokens, c.contract, c.height); got != c.want {
			t.Fatalf("registeredBefore(%x, %d) = %v, want %v", c.contract.ByteValue, c.height, got, c.want)
		}
	}
}
