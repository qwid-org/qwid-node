package services

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
)

// Whole blocks, applied as the node applies them, from below the activation
// height past the waiting time: the account's chain keeps the height it was
// chosen at, and a block that changes its commitment while it waits is refused.
func TestBlocksAcrossTheRandaoActivation(t *testing.T) {
	withTempDB(t)
	savedH, savedMax := common.GetHeight(), common.GetHeightMax()
	t.Cleanup(func() { common.SetHeight(savedH); common.SetHeightMax(savedMax) })
	from := wiredchain.Base + 3
	t.Cleanup(blocks.SetPolicyFeeActivationForTest(from))
	c := wiredchain.New(t)
	for c.Tip.GetHeader().Height < from+1 {
		c.Next(t)
	}
	if _, since := account.GetRandCommit(1); since != from {
		t.Fatalf("the chain was chosen at %d, want %d", since, from)
	}
	if len(c.Tip.BaseBlock.RandReveal) != 0 {
		t.Fatal("a waiting block reveals")
	}
	bad := c.SealSibling(t, c.Tip)
	bad.BaseBlock.RandCommit = blocks.RandaoCommitment([]byte("chosen"))
	c.Reseal(t, &bad)
	if err := blocks.VerifyStakeDependent(bad, c.Tip); err == nil {
		t.Fatal("a new commitment was accepted while the chain waits")
	}
	for c.Tip.GetHeader().Height < from+65 {
		c.Next(t)
	}
	held, since := account.GetRandCommit(1)
	if since != from || len(c.Tip.BaseBlock.RandReveal) == 0 || string(held[:]) != string(c.Tip.BaseBlock.RandReveal) {
		t.Fatalf("after the wait: chosen at %d, reveal %x, held %x", since, c.Tip.BaseBlock.RandReveal, held)
	}
}
