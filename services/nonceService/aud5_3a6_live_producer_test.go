package nonceServices

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// AUD5-3A-6 (design section 5, COORD-02): on the live path a received
// block's producer and header signature are judged before it is applied. A
// forger needs no stake to build a lottery-valid block for a real producer's
// winning second; without the precheck such a block reached application,
// failed there and reset the state, charging nobody.

// liveCounts counts, for one test, the live applications (liveBlockFunds)
// and the resets to the parent (resetToParent); the calls still run.
type liveCounts struct{ funds, resets int }

func countLive(t *testing.T) *liveCounts {
	t.Helper()
	n := &liveCounts{}
	savedFunds, savedReset := liveBlockFunds, resetToParent
	liveBlockFunds = func(b *blocks.Block, p blocks.Block, m *transactionsPool.MerkleTree, live bool) error {
		n.funds++
		return savedFunds(b, p, m, live)
	}
	resetToParent = func(parent int64, err error) bool {
		n.resets++
		return savedReset(parent, err)
	}
	t.Cleanup(func() { liveBlockFunds, resetToParent = savedFunds, savedReset })
	return n
}

// requireBaseBlockPasses: the block passes CheckBaseBlock (the lottery
// included) - only the producer or the header signature is at fault.
func requireBaseBlockPasses(t *testing.T, bl, parent blocks.Block) {
	t.Helper()
	tree, err := blocks.CheckBaseBlock(bl, parent, true)
	tree.Destroy()
	if err != nil {
		t.Fatalf("setup: the block fails CheckBaseBlock: %v", err)
	}
}

// requireRefusedAndCharged: the block was not applied, nothing reset, the
// sender charged once.
func requireRefusedAndCharged(t *testing.T, h int64, n *liveCounts, charges int) {
	t.Helper()
	if n.funds != 0 || common.GetHeight() != h {
		t.Errorf("the block reached application (funds calls %d, height %d)", n.funds, common.GetHeight())
	}
	if n.resets != 0 {
		t.Errorf("%d reset(s) to the parent", n.resets)
	}
	if charges != 1 {
		t.Errorf("the sender was charged %d time(s), want 1", charges)
	}
}

func TestLiveForgedSignatureRefusedAndCharged(t *testing.T) {
	c, charges := wiredNode(t)
	h := c.Tip.GetHeader().Height
	bl := liveNext(t, c)
	sig := append([]byte{}, bl.GetHeader().Signature.GetBytes()...)
	sig[len(sig)/2] ^= 0xFF // the slot byte (sig[0]) kept
	forged, err := common.GetSignatureFromBytes(sig, c.Op.Addr)
	if err != nil {
		t.Fatal(err)
	}
	bl.BaseBlock.BaseHeader.Signature = forged // the header and block hashes exclude it
	requireBaseBlockPasses(t, bl, c.Tip)
	n := countLive(t)

	OnMessage(faultPeer, services.GenerateBlockMessage(bl).GetBytes())
	requireRefusedAndCharged(t, h, n, *charges)
}

// The forger holds a registered key (X) and names itself the operator: its
// signature is valid for the header's OperatorAccount, so only the producer
// check refuses it.
func TestLiveOtherKeyNamingItselfOperatorRefused(t *testing.T) {
	c, charges := wiredNode(t)
	h := c.Tip.GetHeader().Height
	bl := liveNext(t, c)
	bl.BaseBlock.BaseHeader.OperatorAccount = c.X.Addr
	wiredchain.ResealBy(t, &bl, c.X)
	requireBaseBlockPasses(t, bl, c.Tip)
	sigName, sigName2, paused, paused2, err := c.Tip.GetSigNames()
	if err != nil {
		t.Fatal(err)
	}
	if !bl.BaseBlock.BaseHeader.Verify(sigName, sigName2, paused, paused2) {
		t.Fatal("setup: X's header signature does not verify")
	}
	n := countLive(t)

	OnMessage(faultPeer, services.GenerateBlockMessage(bl).GetBytes())
	requireRefusedAndCharged(t, h, n, *charges)
}

func TestLiveGenuineBlockApplies(t *testing.T) {
	c, charges := wiredNode(t)
	h := c.Tip.GetHeader().Height
	bl := liveNext(t, c)
	if err := blocks.LiveProducerRefusal(&bl, c.Tip); err != nil {
		t.Fatalf("the genuine block is refused by the precheck: %v", err)
	}
	n := countLive(t)

	OnMessage(faultPeer, services.GenerateBlockMessage(bl).GetBytes())
	if n.funds != 1 || common.GetHeight() != h+1 {
		t.Fatalf("the genuine block was not applied (funds calls %d, height %d)", n.funds, common.GetHeight())
	}
	if n.resets != 0 || *charges != 0 {
		t.Fatalf("resets %d, charges %d", n.resets, *charges)
	}
}

// TestLiveProducerCheckLocalFaultChargesNobody (Review Focus 5): the key
// records unreadable when the precheck verifies the header - the block is
// left unjudged: not applied, no reset, nobody charged. Readable again, it
// applies.
func TestLiveProducerCheckLocalFaultChargesNobody(t *testing.T) {
	c, charges := wiredNode(t)
	h := c.Tip.GetHeader().Height
	bl := liveNext(t, c)
	msg := services.GenerateBlockMessage(bl).GetBytes()
	n := countLive(t)

	pubkeys.InvalidatePubKeyCache(c.Op.Addr.GetBytes())
	restore := database.FailReadsForTest(common.PubKeyMarshalDBPrefix)
	func() {
		defer restore()
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("a panic escaped: %v", r)
			}
		}()
		OnMessage(faultPeer, msg)
	}()
	if n.funds != 0 || n.resets != 0 || *charges != 0 || common.GetHeight() != h {
		t.Fatalf("local fault: funds calls %d, resets %d, charges %d, height %d - want all 0 and height %d",
			n.funds, n.resets, *charges, common.GetHeight(), h)
	}

	OnMessage(faultPeer, msg)
	if n.funds != 1 || common.GetHeight() != h+1 || *charges != 0 {
		t.Fatalf("without the fault: funds calls %d, height %d, charges %d", n.funds, common.GetHeight(), *charges)
	}
}

// A tip whose scheme configuration cannot be read is this node's state, not
// the block's: the precheck answers a local fault, which charges nobody.
func TestLiveProducerRefusalUnreadableTipConfigIsLocal(t *testing.T) {
	c, _ := wiredNode(t)
	bl := liveNext(t, c)
	tip := c.Tip
	tip.BaseBlock.BaseHeader.Encryption1 = []byte{1}
	if err := blocks.LiveProducerRefusal(&bl, tip); !errors.Is(err, blocks.ErrLocalStorage) {
		t.Fatalf("unreadable tip configuration: %v, want a local fault", err)
	}
}
