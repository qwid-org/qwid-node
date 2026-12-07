package nonceServices

import (
	"bytes"
	"errors"
	"fmt"
	"testing"

	"github.com/qwid-org/qwid-node/account"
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

// requireRefused: the block was not applied, nothing reset, the sender
// charged want times.
func requireRefused(t *testing.T, h int64, n *liveCounts, charges, want int) {
	t.Helper()
	if n.funds != 0 || common.GetHeight() != h {
		t.Errorf("the block reached application (funds calls %d, height %d)", n.funds, common.GetHeight())
	}
	if n.resets != 0 {
		t.Errorf("%d reset(s) to the parent", n.resets)
	}
	if charges != want {
		t.Errorf("the sender was charged %d time(s), want %d", charges, want)
	}
}

// forgedSignature flips a byte of bl's header signature (the slot byte
// kept); the header and block hashes exclude it.
func forgedSignature(t *testing.T, c *wiredchain.Chain, bl *blocks.Block) {
	t.Helper()
	sig := append([]byte{}, bl.GetHeader().Signature.GetBytes()...)
	sig[len(sig)/2] ^= 0xFF
	forged, err := common.GetSignatureFromBytes(sig, c.Op.Addr)
	if err != nil {
		t.Fatal(err)
	}
	bl.BaseBlock.BaseHeader.Signature = forged
}

// otherKeyAsOperator: the forger holds a registered key (X) and names itself
// the operator - its signature is valid for the header's OperatorAccount, so
// only the producer check refuses the block.
func otherKeyAsOperator(t *testing.T, c *wiredchain.Chain, bl *blocks.Block) {
	t.Helper()
	bl.BaseBlock.BaseHeader.OperatorAccount = c.X.Addr
	wiredchain.ResealBy(t, bl, c.X)
	sigName, sigName2, paused, paused2, err := c.Tip.GetSigNames()
	if err != nil {
		t.Fatal(err)
	}
	if !bl.BaseBlock.BaseHeader.Verify(sigName, sigName2, paused, paused2) {
		t.Fatal("setup: X's header signature does not verify")
	}
}

// forgedLiveBlock is the operator's next block made into a forgery by
// forge; with otherRoot its declared state root is not ours.
func forgedLiveBlock(t *testing.T, c *wiredchain.Chain, forge func(*testing.T, *wiredchain.Chain, *blocks.Block), otherRoot bool) blocks.Block {
	t.Helper()
	bl := liveNext(t, c)
	if otherRoot {
		bl.BaseBlock.BaseHeader.StateRoot = common.GetHashFromBytes(bytes.Repeat([]byte{0xD1}, common.HashLength))
		c.Reseal(t, &bl)
	}
	forge(t, c, &bl)
	requireBaseBlockPasses(t, bl, c.Tip)
	if err := blocks.VerifyStateRoot(bl); (err == nil) == otherRoot {
		t.Fatalf("setup: other root %v, state root check %v", otherRoot, err)
	}
	return bl
}

// TestLiveForgedSignatureRefusedAndCharged: a block committing to exactly
// our state whose signature is forged is the block's own fault - refused
// before application, the sender charged once, nothing reset.
func TestLiveForgedSignatureRefusedAndCharged(t *testing.T) {
	c, charges := wiredNode(t)
	h := c.Tip.GetHeader().Height
	bl := forgedLiveBlock(t, c, forgedSignature, false)
	n := countLive(t)
	OnMessage(faultPeer, services.GenerateBlockMessage(bl).GetBytes())
	requireRefused(t, h, n, *charges, 1)
}

func TestLiveOtherKeyNamingItselfOperatorRefused(t *testing.T) {
	c, charges := wiredNode(t)
	h := c.Tip.GetHeader().Height
	bl := forgedLiveBlock(t, c, otherKeyAsOperator, false)
	n := countLive(t)
	OnMessage(faultPeer, services.GenerateBlockMessage(bl).GetBytes())
	requireRefused(t, h, n, *charges, 1)
}

// TestLiveHonestProducerOnDivergedNodeNotCharged (fix round 1): our staking
// state diverged after the genuine producer sealed its block on the
// network's state - here it names another operator for delegated account 1 -
// so the precheck refuses the producer, but the block's root is the
// network's, not ours: nobody is charged.
func TestLiveHonestProducerOnDivergedNodeNotCharged(t *testing.T) {
	c, charges := wiredNode(t)
	h := c.Tip.GetHeader().Height
	bl := liveNext(t, c)
	account.StakingRWMutex.Lock()
	saved := account.StakingAccounts[1].Operator
	account.StakingAccounts[1].Operator = c.X.Addr.ByteValue
	account.StakingRWMutex.Unlock()
	t.Cleanup(func() {
		account.StakingRWMutex.Lock()
		account.StakingAccounts[1].Operator = saved
		account.StakingRWMutex.Unlock()
	})
	if err := blocks.LiveProducerRefusal(&bl, c.Tip); err == nil {
		t.Fatal("setup: the diverged state does not refuse the producer")
	}
	n := countLive(t)
	OnMessage(faultPeer, services.GenerateBlockMessage(bl).GetBytes())
	requireRefused(t, h, n, *charges, 0)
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

// countRoots counts the state-root computations of the refusal step.
func countRoots(t *testing.T) *int {
	t.Helper()
	n := 0
	saved := verifyLiveStateRoot
	verifyLiveStateRoot = func(b blocks.Block) error {
		n++
		return saved(b)
	}
	t.Cleanup(func() { verifyLiveStateRoot = saved })
	return &n
}

// forgedOperatorSignature: the header names X (a registered key, not the
// account's operator) but is signed by Op - the signature is invalid for the
// operator it names, and that operator is not eligible.
func forgedOperatorSignature(t *testing.T, c *wiredchain.Chain, bl *blocks.Block) {
	t.Helper()
	bl.BaseBlock.BaseHeader.OperatorAccount = c.X.Addr
	c.Reseal(t, bl)
}

// TestLiveForgedSignatureChargedWithoutRoot (fix round 2, ruling R16): a
// header signature failure is the block's own whatever root it declares -
// the key registry as of the parent is not staking state - so the sender is
// charged once and no state root is computed: a forger without a key or
// stake cannot make the node compute a root or write a mismatch dump. The
// signature is the precheck's first check, so a forged signature naming an
// ineligible operator ends there too.
func TestLiveForgedSignatureChargedWithoutRoot(t *testing.T) {
	for name, forge := range map[string]func(*testing.T, *wiredchain.Chain, *blocks.Block){
		"real operator":       forgedSignature,
		"ineligible operator": forgedOperatorSignature,
	} {
		for _, otherRoot := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/other root %v", name, otherRoot), func(t *testing.T) {
				c, charges := wiredNode(t)
				h := c.Tip.GetHeader().Height
				bl := forgedLiveBlock(t, c, forge, otherRoot)
				err := blocks.LiveProducerRefusal(&bl, c.Tip)
				if !errors.Is(err, blocks.ErrLiveHeaderSignature) {
					t.Errorf("the precheck's refusal %v is not the header signature's", err)
				}
				n := countLive(t)
				roots := countRoots(t)
				OnMessage(faultPeer, services.GenerateBlockMessage(bl).GetBytes())
				requireRefused(t, h, n, *charges, 1)
				if *roots != 0 {
					t.Errorf("%d state root computation(s) for a forged signature", *roots)
				}
			})
		}
	}
}

// TestLiveProducerRefusalComparesRoot (fix round 2): a producer refusal (a
// valid signature by X naming itself) is judged on our staking state, so the
// root is computed once: matching -> charged, other -> not charged.
func TestLiveProducerRefusalComparesRoot(t *testing.T) {
	for _, otherRoot := range []bool{false, true} {
		t.Run(fmt.Sprintf("other root %v", otherRoot), func(t *testing.T) {
			c, charges := wiredNode(t)
			h := c.Tip.GetHeader().Height
			bl := forgedLiveBlock(t, c, otherKeyAsOperator, otherRoot)
			n := countLive(t)
			roots := countRoots(t)
			OnMessage(faultPeer, services.GenerateBlockMessage(bl).GetBytes())
			want := 1
			if otherRoot {
				want = 0
			}
			requireRefused(t, h, n, *charges, want)
			if *roots != 1 {
				t.Errorf("%d state root computation(s), want 1", *roots)
			}
		})
	}
}
