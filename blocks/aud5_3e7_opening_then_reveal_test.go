package blocks

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Stage 3E task 7 (KEYS-08 residual): an address reveal after a commitment
// registration of the same sender in one block fails at application, after
// the block check accepted it. The check refuses the order; the other order
// stays valid.

// The check and application judge the same block with the same refusal.
func TestOpeningThenAddressRevealRefused(t *testing.T) {
	_, reveal, reg := openingPair(t)
	freshMainPool(t)
	last := parentAt(t, common.GetHeight())
	bl := childOf(last, pooled(t, reg, reveal)...)

	_, _, checkErr := CheckBlockTransfers(bl, last, nil, true, NoAttestationSettlement(last))
	if checkErr == nil {
		t.Fatal("the block check accepted an address reveal after its sender's opening")
	}
	if !strings.Contains(checkErr.Error(), "after its commitment registration in the same block") {
		t.Fatalf("unexpected refusal: %v", checkErr)
	}
	// Application runs the same judgement (CheckBlockAndTransferFunds calls
	// CheckBlockTransfers with onlyCheck=false) on a fresh pool and state.
	freshMainPool(t)
	bl2 := childOf(last, pooled(t, reg, reveal)...)
	_, _, applyErr := CheckBlockTransfers(bl2, last, nil, false, NoAttestationSettlement(last))
	if applyErr == nil || applyErr.Error() != checkErr.Error() {
		t.Fatalf("check and application differ: %v / %v", checkErr, applyErr)
	}
}

func TestRevealThenOpeningStillValid(t *testing.T) {
	_, reveal, reg := openingPair(t)
	freshMainPool(t)
	last := parentAt(t, common.GetHeight())
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, reveal, reg)...), last, nil, true, NoAttestationSettlement(last)); err != nil {
		t.Fatalf("a block ordered reveal, then opening was refused: %v", err)
	}
}

// The producer builds neither order of the pair: it keeps the opening and
// holds the reveal back, and the block it builds applies.
func TestProducerBuildsNeitherOrder(t *testing.T) {
	_, reveal, reg := openingPair(t)
	freshMainPool(t, reveal, reg)
	height := common.GetHeight() + 1
	for _, order := range [][]transactionsDefinition.Transaction{{reg, reveal}, {reveal, reg}} {
		kept := FilterUnbuildableTransactions(order, height)
		if len(kept) != 1 || kept[0].Hash != reg.Hash {
			t.Fatalf("the producer kept %d transactions, want only the opening", len(kept))
		}
		last := parentAt(t, common.GetHeight())
		if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, kept...)...), last, nil, true, NoAttestationSettlement(last)); err != nil {
			t.Fatalf("the block the producer builds was refused: %v", err)
		}
	}
}
