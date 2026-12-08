package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

// Stage 3E section 1.5: the lottery evidence (node-local) counts a bonus only
// on our staking snapshot AT the block's parent, only from attestations, and
// never more than the binding rule settles on the same parent state. The
// setup (evidenceSetup, evidenceBlock, genuineNonce, forgedNonce) is in
// aud5_3a5_lottery_evidence_test.go.

// Validators' oracle proofs no longer weigh the bonus (stage 3E, owner
// decision 1): a genuine fresh nonce of validator account 2 in OracleProofs
// does not complete it.
func TestEvidenceIgnoresOracleProofs(t *testing.T) {
	k, parent, snap := evidenceSetup(t)
	bl := evidenceBlock(t, k, parent, snap, 3)
	bl.BaseBlock.Attestations = [][]byte{genuineNonce(t, k, 200, parent), genuineNonce(t, k, 201, parent)}
	bl.BaseBlock.OracleProofs = [][]byte{genuineNonce(t, k, 2, parent)}
	bl = resealTestBlock(t, k, bl)
	if err := CheckLottery(bl, parent); err != nil {
		t.Fatalf("setup: CheckLottery refuses: %v", err)
	}
	if err := CheckLotteryEvidence(bl, parent, snap, evidenceParentHeight); err == nil {
		t.Fatal("a validator's oracle proof counted for the bonus")
	}
}

// On a snapshot below the parent - the nearest one within
// MinNumberOfBlocksInStake, ruling R23 - no bonus counts: the header links
// only if it wins without one (controller decision 5).
func TestEvidenceNoBonusOffParentSnapshot(t *testing.T) {
	k, parent, _ := evidenceSetup(t)
	if err := account.StoreStakingAccounts(evidenceParentHeight - 1); err != nil {
		t.Fatal(err)
	}
	older, err := account.ReadStakingSnapshotAt(evidenceParentHeight - 1)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := account.ReadStakingSnapshotAt(evidenceParentHeight)
	if err != nil {
		t.Fatal(err)
	}
	atts := [][]byte{genuineNonce(t, k, 200, parent), genuineNonce(t, k, 201, parent), genuineNonce(t, k, 202, parent)}
	bl := evidenceBlock(t, k, parent, snap, 3)
	bl.BaseBlock.Attestations = atts
	bl = resealTestBlock(t, k, bl)
	if err := CheckLotteryEvidence(bl, parent, snap, evidenceParentHeight); err != nil {
		t.Fatalf("control: on the parent's snapshot the bonus did not count: %v", err)
	}
	if err := CheckLotteryEvidence(bl, parent, older, evidenceParentHeight); err == nil {
		t.Fatal("a bonus counted on a snapshot below the parent")
	}
	plain := evidenceBlock(t, k, parent, snap, 0)
	plain.BaseBlock.Attestations = atts
	plain = resealTestBlock(t, k, plain)
	if err := CheckLotteryEvidence(plain, parent, older, evidenceParentHeight); err != nil {
		t.Fatalf("a header winning without a bonus was refused on an older snapshot: %v", err)
	}
}

// On the parent's snapshot - the parent's state - the evidence never
// accepts a ticket the binding rule refuses: whatever it accepts wins with
// the settlement's bonus.
func TestEvidenceNeverExceedsBindingOnParentSnapshot(t *testing.T) {
	k, parent, snap := evidenceSetup(t)
	view := account.LiveView(evidenceParentHeight + 1)
	g := func(id uint8) []byte { return genuineNonce(t, k, id, parent) }
	// Each block's attestations, and the authentic, authorised, distinct,
	// non-producer ones among them: the most any block the binding rule
	// accepts could settle (the block itself, with a forged, repeated,
	// producer's or unauthorised entry, is invalid in full validation).
	type set struct{ embedded, bound [][]byte }
	a200, a201, a202, a203 := g(200), g(201), g(202), g(203)
	sets := []set{
		{[][]byte{a200}, [][]byte{a200}},
		{[][]byte{a200, forgedNonce(t, k, 201, parent), a202}, [][]byte{a200, a202}},
		{[][]byte{a200, a201, a202, a203}, [][]byte{a200, a201, a202, a203}},
		{[][]byte{g(1), a203, a203, g(205)}, [][]byte{a203}},
	}
	accepted, refused := 0, 0
	base := signedTestBlock(t, k, evidenceParentHeight+1, parent, common.Hash{})
	base.BaseBlock.BaseHeader.Difficulty = evidenceDifficulty
	for i, st := range sets {
		bound, err := settle(view, st.bound, parent, account.GetReward(parent.GetBlockSupply()))
		if err != nil {
			t.Fatal(err)
		}
		if bound.Q == 0 {
			t.Fatalf("set %d: setup gives no bonus", i)
		}
		for s := parent.GetBlockTimeStamp() + 1; s < parent.GetBlockTimeStamp()+400; s++ {
			bl := base
			bl.BaseBlock.BlockTimeStamp = s
			bl.BaseBlock.Attestations = st.embedded
			bl = resealTestBlock(t, k, bl)
			if CheckLotteryEvidence(bl, parent, snap, evidenceParentHeight) != nil {
				refused++
				continue
			}
			accepted++
			if err := CheckLotteryWeighted(bl, parent, bound.Q); err != nil {
				t.Fatalf("set %d, second %d: the evidence accepted a ticket the settlement's bonus %d refuses", i, s, bound.Q)
			}
		}
	}
	if accepted == 0 || refused == 0 {
		t.Fatalf("degenerate draw: %d accepted, %d refused", accepted, refused)
	}
}
