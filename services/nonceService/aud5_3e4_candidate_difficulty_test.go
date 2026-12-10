package nonceServices

import (
	"errors"
	"fmt"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// AUD5-3E-4, stage 3E section 4 (producer parity): the producer's candidate
// declares the difficulty the controller gives on its tip
// (blocks.NextDifficulty on our stored chain), its second wins the lottery
// at that difficulty, and the check every validator runs accepts it; the
// same candidate declaring one more is refused for its difficulty, not as a
// local fault.
func TestCandidateDeclaresNextDifficulty(t *testing.T) {
	c := withOwnNonceChain(t)
	for i := 0; i < 40; i++ { // past MinNumberOfBlocksInStake: the stake matured
		c.store()
	}
	tip := c.stored[len(c.stored)-1]
	d, err := blocks.NextDifficulty(tip, blocks.StoredTimes(tip))
	if err != nil {
		t.Fatal(err)
	}
	nonce, _ := c.ownNonce()
	var s blocks.AttestationSettlement
	bl, err := untilWinning(t, func() (blocks.Block, error) {
		var bl blocks.Block
		var err error
		bl, s, err = services.CreateBlockFromNonceMessage([]transactionsDefinition.Transaction{nonce}, tip, nil, nil)
		return bl, err
	})
	if err != nil {
		t.Fatalf("no candidate was built: %v", err)
	}
	if got := bl.GetHeader().Difficulty; got != d {
		t.Fatalf("the candidate declares difficulty %d, the controller gives %d", got, d)
	}
	if err := blocks.CheckLottery(bl, tip); err != nil {
		t.Fatalf("the candidate's second does not win at its difficulty: %v", err)
	}
	savedTree := transactionsPool.GlobalMerkleTree
	transactionsPool.InitPermanentTrie() // the checks build the block's tree
	t.Cleanup(func() { transactionsPool.GlobalMerkleTree = savedTree })
	if err := services.CheckOwnCandidate(bl, tip, nil, s); err != nil {
		t.Fatalf("the own-candidate check refuses the candidate: %v", err)
	}
	tree, err := blocks.CheckBaseBlock(bl, tip, false)
	if err != nil {
		t.Fatalf("CheckBaseBlock refuses the candidate: %v", err)
	}
	tree.Destroy()

	bad := bl
	bad.BaseBlock.BaseHeader.Difficulty = d + 1
	if bad.BlockHash, err = bad.CalcBlockHash(); err != nil {
		t.Fatal(err)
	}
	tree, err = blocks.CheckBaseBlock(bad, tip, false)
	tree.Destroy()
	want := fmt.Sprintf("declared difficulty %d does not match the expected difficulty %d", d+1, d)
	if err == nil || errors.Is(err, blocks.ErrLocalStorage) || err.Error() != want {
		t.Fatalf("the candidate declaring %d: %v, want %q", d+1, err, want)
	}
}
