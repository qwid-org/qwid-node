package nonceServices

import (
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// R4-CONSENSUS-04 (fix plan 03): on the live path the producer facts - the
// header signature, the operator and the eligibility (blocks.LiveProducerFacts)
// - are judged before CheckBaseBlock, and the exact lottery after it. A
// registered key that operates nothing used to make every node run a full
// CheckBaseBlock (up to 255 proofs and 254 attestations) under BlockMutex
// per message, uncharged when it declared another state root.

// countBases counts the live handler's CheckBaseBlock calls.
func countBases(t *testing.T) *int {
	t.Helper()
	n := 0
	saved := checkLiveBase
	checkLiveBase = func(b, p blocks.Block, force bool) (*transactionsPool.MerkleTree, error) {
		n++
		return saved(b, p, force)
	}
	t.Cleanup(func() { checkLiveBase = saved })
	return &n
}

// stakelessNonce is k's nonce for delegated account id at height on parent.
func stakelessNonce(t *testing.T, k *wiredchain.Key, id int, height int64, parent common.Hash) []byte {
	t.Helper()
	opt := make([]byte, 8+common.HashLength)
	copy(opt[:8], common.GetByteInt64(height))
	copy(opt[8:], parent.GetBytes())
	opt = append(opt, common.GetByteInt64(10_000_000)...)
	opt = append(opt, common.GetByteInt64(0)...)
	opt = append(opt, common.BytesToLenAndBytes(nil)...)
	opt = append(opt, common.BytesToLenAndBytes(nil)...)
	tx := transactionsDefinition.Transaction{
		TxData:  transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(int16(id)), OptData: opt},
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.Addr, SendingTime: 1},
		Height:  height,
	}
	k.SignNonce(t, &tx)
	return tx.GetBytes()
}

// TestStakelessForgerNeverReachesCheckBaseBlock: X, a registered key without
// stake, names itself operator and embeds 255 proofs and 254 attestations it
// signs itself; the block passes CheckBaseBlock. Declaring another state
// root it is refused 20 times without a CheckBaseBlock run and uncharged
// (ruling R15); declaring ours it is charged once, still without one.
func TestStakelessForgerNeverReachesCheckBaseBlock(t *testing.T) {
	saved := common.AttestationSlots
	common.AttestationSlots = 255
	t.Cleanup(func() { common.AttestationSlots = saved })
	c, charges := wiredNode(t)
	h := c.Tip.GetHeader().Height
	parent := c.Tip

	bl := liveNext(t, c)
	bl.BaseBlock.BaseHeader.StateRoot = common.Hash{0xD1}
	var proofs, atts [][]byte
	for id := 1; id <= 255; id++ {
		proofs = append(proofs, stakelessNonce(t, c.X, id, h+1, parent.BlockHash))
		if id != 1 {
			atts = append(atts, stakelessNonce(t, c.X, id, h+1, parent.BlockHash))
		}
	}
	data, err := blocks.OracleDataFromProofs(proofs)
	if err != nil {
		t.Fatal(err)
	}
	bl.BaseBlock.OracleProofs, bl.BaseBlock.Attestations, bl.BaseBlock.PriceOracleData = proofs, atts, data
	c.Reseal(t, &bl)
	otherKeyAsOperator(t, c, &bl)
	requireBaseBlockPasses(t, bl, parent)

	bases := countBases(t)
	n := countLive(t)
	msg := services.GenerateBlockMessage(bl).GetBytes()
	const sends = 20
	start := time.Now()
	for i := 0; i < sends; i++ {
		OnMessage(faultPeer, msg)
	}
	t.Logf("%d forged blocks (%d bytes each, another root): %s per message", sends, len(msg), (time.Since(start) / sends).Truncate(time.Microsecond))
	if *bases != 0 {
		t.Errorf("CheckBaseBlock ran %d time(s) for a stake-less forger's blocks, want 0", *bases)
	}
	requireRefused(t, h, n, *charges, 0)

	// The same forgery declaring our root is the block's own fault: charged.
	ours := forgedLiveBlock(t, c, otherKeyAsOperator, false)
	clear(refusalCooldown)
	OnMessage(faultPeer, services.GenerateBlockMessage(ours).GetBytes())
	if *bases != 0 {
		t.Errorf("CheckBaseBlock ran %d time(s), want 0", *bases)
	}
	requireRefused(t, h, n, *charges, 1)
}

// TestLiveGarbageHeaderRefusedWithoutPanic: the producer facts now see a
// block before CheckBaseBlock; a decodable block naming delegated account 0
// or 300, or carrying an empty-bodied signature, is refused - never a panic -
// and charged (a bad signature always, an operator refusal on our root).
func TestLiveGarbageHeaderRefusedWithoutPanic(t *testing.T) {
	for name, forge := range map[string]func(*testing.T, *wiredchain.Chain, *blocks.Block){
		"delegated account 0": func(t *testing.T, c *wiredchain.Chain, bl *blocks.Block) {
			bl.BaseBlock.BaseHeader.DelegatedAccount = common.GetDelegatedAccountAddress(0)
			c.Reseal(t, bl)
		},
		"delegated account 300": func(t *testing.T, c *wiredchain.Chain, bl *blocks.Block) {
			bl.BaseBlock.BaseHeader.DelegatedAccount = common.GetDelegatedAccountAddress(300)
			c.Reseal(t, bl)
		},
		"one-byte signature": func(t *testing.T, c *wiredchain.Chain, bl *blocks.Block) {
			sig, err := common.GetSignatureFromBytes([]byte{0}, c.Op.Addr)
			if err != nil {
				t.Fatal(err)
			}
			bl.BaseBlock.BaseHeader.Signature = sig
		},
	} {
		t.Run(name, func(t *testing.T) {
			c, charges := wiredNode(t)
			h := c.Tip.GetHeader().Height
			bl := liveNext(t, c)
			forge(t, c, &bl)
			bases := countBases(t)
			n := countLive(t)
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Fatalf("panic: %v", r)
					}
				}()
				OnMessage(faultPeer, services.GenerateBlockMessage(bl).GetBytes())
			}()
			if *bases != 0 {
				t.Errorf("CheckBaseBlock ran %d time(s), want 0", *bases)
			}
			requireRefused(t, h, n, *charges, 1)
		})
	}
}

// TestForgedBlockHashDropsNoLiveCandidate: before CheckBaseBlock a block's
// BlockHash is only the sender's claim. A stake-less key's block refused by
// the producer facts, carrying another block's hash, must not drop that
// block's live candidate (its st expectations).
func TestForgedBlockHashDropsNoLiveCandidate(t *testing.T) {
	c, charges := wiredNode(t)
	h := c.Tip.GetHeader().Height
	candidate := common.Hash{0xCA, 0xFE}
	for _, otherRoot := range []bool{true, false} {
		bl := forgedLiveBlock(t, c, otherKeyAsOperator, otherRoot)
		bl.BlockHash = candidate
		var dropped []common.Hash
		saved := discardLiveCandidate
		discardLiveCandidate = func(hash common.Hash) { dropped = append(dropped, hash); saved(hash) }
		n := countLive(t)
		before := *charges
		clear(refusalCooldown)
		OnMessage(faultPeer, services.GenerateBlockMessage(bl).GetBytes())
		discardLiveCandidate = saved
		if len(dropped) != 0 {
			t.Errorf("other root %v: a refused block naming hash %x dropped live candidate(s) %x", otherRoot, candidate[:2], dropped)
		}
		want := 0
		if !otherRoot {
			want = 1
		}
		requireRefused(t, h, n, *charges-before, want)
	}
}
