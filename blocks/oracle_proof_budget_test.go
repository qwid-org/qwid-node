package blocks

import (
	"bytes"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// Consensus (audit 2026-11-15): a block's encoded oracle proofs must fit
// common.MaxOracleProofBudgetBytes, the room the nonce topic it is broadcast
// on has for them. A larger block could reach peers only through sync.
func proofsOfTotal(total int) [][]byte {
	const each = 1 << 20
	var out [][]byte
	for total > 0 {
		n := each
		if total < n {
			n = total
		}
		out = append(out, bytes.Repeat([]byte{7}, n))
		total -= n
	}
	return out
}

func TestBlockOverTheProofBudgetIsRefused(t *testing.T) {
	parent := parentAt(t, 99)
	blk := childOf(parent)
	blk.BaseBlock.OracleProofs = proofsOfTotal(int(common.MaxOracleProofBudgetBytes))
	err := AuthenticateOracleProofs(blk, parent, parent.GetHeader().Height)
	if err == nil || !strings.Contains(err.Error(), "budget") {
		t.Fatalf("a block over the oracle proof budget was not refused for it: %v", err)
	}
}

func TestWhatTheProducerKeepsFitsTheBudget(t *testing.T) {
	kept := FitOracleProofs(proofsOfTotal(2 * int(common.MaxOracleProofBudgetBytes)))
	if err := oracleProofBudgetError(kept); err != nil {
		t.Fatalf("the proofs the producer keeps break the budget: %v", err)
	}
	used := 4
	for _, pb := range kept {
		used += len(pb) + 4
	}
	room := int(common.MaxOracleProofBudgetBytes) - used - 4 // one more proof's payload
	exact := append(append([][]byte{}, kept...), make([]byte, room))
	if err := oracleProofBudgetError(exact); err != nil {
		t.Fatalf("proofs filling the budget exactly were refused: %v", err)
	}
	over := append(append([][]byte{}, kept...), make([]byte, room+1))
	if err := oracleProofBudgetError(over); err == nil {
		t.Fatal("proofs one byte over the budget were accepted")
	}
}

// GENESIS-04: the per-proof limit MaxOracleProofSize was enforced only by
// the decoder. It is a rule of the block check and of the producer's fit
// too, so a block assembled in memory obeys what a decoded one must.
func TestOversizedProofRefusedByBudgetCheck(t *testing.T) {
	oversized := [][]byte{make([]byte, MaxOracleProofSize+1)}
	if err := oracleProofBudgetError(oversized); err == nil {
		t.Fatal("a proof above MaxOracleProofSize, within the block's budget, was accepted")
	}
	if err := oracleProofBudgetError([][]byte{make([]byte, MaxOracleProofSize)}); err != nil {
		t.Fatalf("a proof of exactly MaxOracleProofSize was refused: %v", err)
	}
	parent := parentAt(t, 99)
	blk := childOf(parent)
	blk.BaseBlock.OracleProofs = oversized
	if err := AuthenticateOracleProofs(blk, parent, parent.GetHeader().Height); err == nil || !strings.Contains(err.Error(), "MaxOracleProofSize") {
		t.Fatalf("AuthenticateOracleProofs = %v, want a per-proof size refusal", err)
	}
}

func TestFitOracleProofsDropsOversizedProof(t *testing.T) {
	small := bytes.Repeat([]byte{1}, 100)
	at := make([]byte, MaxOracleProofSize)
	over := make([]byte, MaxOracleProofSize+1)
	kept := FitOracleProofs([][]byte{small, over, at})
	if len(kept) != 2 || !bytes.Equal(kept[0], small) || len(kept[1]) != MaxOracleProofSize {
		t.Fatalf("FitOracleProofs kept %d proof(s); want the small one and the one at the limit", len(kept))
	}
	if err := oracleProofBudgetError(kept); err != nil {
		t.Fatalf("the proofs the producer keeps are refused: %v", err)
	}
}
