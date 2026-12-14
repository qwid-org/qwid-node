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
	tokens := map[[common.AddressLength]byte]stateDB.TokenInfo{token.ByteValue: {Name: "T", Symbols: "T", RegHeight: 7}}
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

// TestRegisteredFor (fix round 1, M-2): an order after its token's deploy in
// the same block executed against a registered token; one before it, or
// in the block of a token registered by another block's deploy, did not.
func TestRegisteredFor(t *testing.T) {
	token := addr(1)
	tokens := map[[common.AddressLength]byte]stateDB.TokenInfo{token.ByteValue: {RegHeight: 7}}
	if registeredFor(tokens, token, 7, map[[common.AddressLength]byte]bool{}) {
		t.Fatal("an order before the deploy in the registering block counted")
	}
	if !registeredFor(tokens, token, 7, map[[common.AddressLength]byte]bool{token.ByteValue: true}) {
		t.Fatal("an order after the deploy in the registering block did not count")
	}
	if !registeredFor(tokens, token, 8, map[[common.AddressLength]byte]bool{}) {
		t.Fatal("an order in a later block did not count")
	}
	if registeredFor(tokens, token, 6, map[[common.AddressLength]byte]bool{token.ByteValue: true}) {
		t.Fatal("an order before the registering block counted")
	}
	if registeredFor(tokens, addr(2), 7, map[[common.AddressLength]byte]bool{addr(2).ByteValue: true}) {
		t.Fatal("a deployed contract that is no registered token counted")
	}
}
