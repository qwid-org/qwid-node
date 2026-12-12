package qwid

// Adopted from the review of the R2-SALE-02 follow-up (fc320da5): its N2
// check failed on it and pins VoidFinal's difference; TestVoidBlockRefusal
// came with the fix.

import (
	"math"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// Every text a node or the client can answer a VOID request with is no
// answer, and so is a record whose height is not positive.
func TestRevSale02FUParseVOIDTexts(t *testing.T) {
	for _, r := range []string{
		"Invalid signature with length 0", // an older node, from loopback
		"Private operations only allowed from localhost",
		"Invalid signature", "Invalid operation", "wrong query", "wrong query length",
		"Error with message. Too small length calling server", "internal error in VOID",
		"Timeout", "VOID: the node has no block database open", "VOID: the void record has 8 bytes",
		"CX\x00", "",
	} {
		if _, _, err := ParseVOID([]byte(r)); err == nil {
			t.Errorf("%q read as an answer", r)
		}
	}
	for _, c := range []int64{0, -1, math.MinInt64} {
		if _, _, err := ParseVOID(append([]byte("CX"), common.VoidedRecord(c, common.VoidedCancelled)...)); err == nil {
			t.Errorf("height %d read as an answer", c)
		}
	}
	// N2: VoidFinal does not wrap on a void block near MaxInt64.
	c, v, err := ParseVOID(append([]byte("CX"), common.VoidedRecord(math.MaxInt64-5, common.VoidedCancelled)...))
	if err == nil && v && VoidFinal(c, 1000) {
		t.Errorf("a void block %d parses and is final at tip 1000", c)
	}
}

// N2: a void block above the tip + 1 is no answer; at the tip + 1 (a block
// being applied) it is.
func TestVoidBlockRefusal(t *testing.T) {
	for _, c := range []struct {
		block, height int64
		ok            bool
	}{{999, 1000, true}, {1001, 1000, true}, {1002, 1000, false}, {math.MaxInt64 - 5, 1000, false}, {math.MaxInt64, math.MaxInt64, true}} {
		if err := VoidBlockRefusal(c.block, c.height); (err == nil) != c.ok {
			t.Errorf("VoidBlockRefusal(%d, %d) = %v", c.block, c.height, err)
		}
	}
	if VoidFinal(math.MaxInt64-5, 1000) || !VoidFinal(1000, 1000+common.MaxForkRewindDepth+1) || VoidFinal(1000, 1000+common.MaxForkRewindDepth) {
		t.Fatal("VoidFinal")
	}
}
