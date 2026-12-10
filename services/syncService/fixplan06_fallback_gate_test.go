package syncServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// R2-NETWORK-04 (fix plan 06): a fallback slot - the h+1 header fetched on
// its signature and link - opens only for a header whose producer
// application admits on our live tip state (fallbackProducer). Port of run
// 2's TestResearchR2BxBodiesForNoStakeHeadersStayInD0 and run 3's
// TestResearchR3FallbackSlotHoldsUnverifiedBodies.

// fallbackOnlyBlock is k's block on parent listing txs, its difficulty one
// off the controller's: its producer is eligible on our tip, but
// linkedHeader does not link it - an h+1 header fetched as the fallback.
func fallbackOnlyBlock(t *testing.T, k *h2Key, parent blocks.Block, txs []common.Hash) blocks.Block {
	t.Helper()
	return h2BlockWithTxs(t, k, parent, 1, txs)
}

func inD0(b transactionsDefinition.Transaction) bool {
	return transactionsDefinition.CheckFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], b.Hash.GetBytes())
}

func TestStakelessHeaderOpensNoFallbackSlot(t *testing.T) {
	chain, k, _ := withBodyFetch(t)
	withSweepClocks(t)
	charges := countSyncCharges(t)
	src := [4]byte{203, 0, 113, 60}
	forgetHeaderRequests(src)
	t.Cleanup(func() { forgetHeaderRequests(src) })
	bodies := []transactionsDefinition.Transaction{n01Body(t, 0x61), n01Body(t, 0x62)}
	hashes := []common.Hash{bodies[0].Hash, bodies[1].Hash}

	// A registered key without stake names the staked account 1: authentic
	// (signature, link, list), its producer not account 1's operator.
	stranger := newH2Key(t)
	forged := h2BlockWithTxs(t, stranger, chain[60], 0, hashes)
	recordHeaderRequest(src, 60, 70)
	OnMessage(src, shMessage(heightsFrom(60, 2), []blocks.Block{chain[60], forged}))
	pendingMissing(t, 0, "a stake-less key's h+1 header")
	for _, b := range bodies {
		if transactionServices.BodyExpected(b.Hash.GetBytes()) {
			t.Fatalf("a stake-less key's h+1 header opened a fallback slot: body %x is expected", b.Hash.GetBytes()[:8])
		}
	}
	transactionServices.OnMessage(bodyServer, n01Bx(bodies...))
	for _, b := range bodies {
		if inD0(b) {
			t.Fatalf("body %x of a stake-less key's header was stored", b.Hash.GetBytes()[:8])
		}
	}
	if *charges != 0 {
		t.Fatalf("a refused fallback header charged %d time(s), want 0", *charges)
	}

	// The same list in a header by account 1's operator that linkedHeader
	// does not link (its difficulty is one off): the fallback takes it.
	honest := fallbackOnlyBlock(t, k, chain[60], hashes)
	recordHeaderRequest(src, 60, 70)
	OnMessage(src, shMessage(heightsFrom(60, 2), []blocks.Block{chain[60], honest}))
	for _, b := range bodies {
		if !transactionServices.BodyExpected(b.Hash.GetBytes()) {
			t.Fatalf("the eligible producer's h+1 header got no fallback slot: body %x not expected", b.Hash.GetBytes()[:8])
		}
	}
	pendingMissing(t, 2, "the eligible producer's h+1 header")
	if *charges != 0 {
		t.Fatalf("charged %d time(s), want 0", *charges)
	}
}

// TestFallbackGateEqualsApplicationProducerRules: on one state - our tip,
// the block's parent - the fallback gate refuses nothing the batch judge
// (judgeBatchBlock) or application (CheckBlockAndTransferFunds) accepts, and
// it refuses exactly the blocks they refuse for a producer rule; the lottery,
// the header signature (authenticBatchHeader's) and a registry fault are not
// its to judge. A pending operator change is read through OperatorAt by all
// three; one that is due needs a height above OperatorChangeDelayBlocks
// (8640), beyond this fixture, so the operator rule is shown with an
// operator replaced and a change not yet due.
func TestFallbackGateEqualsApplicationProducerRules(t *testing.T) {
	stranger := func(t *testing.T, c *wiredchain.Chain, bl *blocks.Block) {
		bl.BaseBlock.BaseHeader.OperatorAccount = c.X.Addr
		wiredchain.ResealBy(t, bl, c.X)
	}
	// producedFor moves bl to delegated account n with operator op, at a
	// second that wins n's lottery, signed by signer: only the producer
	// rules can refuse it.
	producedFor := func(t *testing.T, c *wiredchain.Chain, bl *blocks.Block, n int16, op common.Address, signer *wiredchain.Key) {
		parent, h := c.Tip, bl.GetHeader().Height
		addr := common.GetDelegatedAccountAddress(n)
		ts, ok := blocks.WinningSecond(parent, addr, h, parent.GetBlockTimeStamp()+1, parent.GetBlockTimeStamp()+1_000_000, 0, bl.GetHeader().Difficulty)
		if !ok {
			t.Fatalf("no winning second for delegated account %d", n)
		}
		bl.BaseBlock.BaseHeader.DelegatedAccount, bl.BaseBlock.BaseHeader.OperatorAccount = addr, op
		bl.BaseBlock.BlockTimeStamp = ts
		bl.BaseBlock.BaseHeader.SignatureMessage = blocks.NonceMessage(ts, addr, parent, h)
		wiredchain.ResealBy(t, bl, signer)
	}
	delegatedID := func(n int16) func(*testing.T, *wiredchain.Chain, *blocks.Block) {
		return func(t *testing.T, c *wiredchain.Chain, bl *blocks.Block) { producedFor(t, c, bl, n, c.Op.Addr, c.Op) }
	}
	var k *wiredchain.Key
	rows := []struct {
		name    string
		setup   func(*testing.T, *wiredchain.Chain)
		forge   func(*testing.T, *wiredchain.Chain, *blocks.Block)
		fault   bool
		gate    bool // the gate admits it
		refused bool // the judge and application refuse it
	}{
		{name: "honest", gate: true},
		{name: "stranger operator", forge: stranger, refused: true},
		{name: "outside the top 128", setup: func(t *testing.T, c *wiredchain.Chain) {
			for n := 2; n <= account.MaxActiveStakingNodes+1; n++ {
				stakeAndOperate(t, [common.AddressLength]byte{0xEE, byte(n)}, n, common.MinStakingForNode+1, c.Tip.GetHeader().Height)
			}
		}, refused: true},
		{name: "immature stake", setup: func(t *testing.T, c *wiredchain.Chain) {
			k = wiredchain.NewKey(t)
			stakeAndOperate(t, k.Addr.ByteValue, 2, common.MinStakingForNode, c.Tip.GetHeader().Height)
		}, forge: func(t *testing.T, c *wiredchain.Chain, bl *blocks.Block) {
			producedFor(t, c, bl, 2, k.Addr, k)
		}, refused: true},
		{name: "delegated id 0", forge: delegatedID(0), refused: true},
		{name: "delegated id 256", forge: delegatedID(256), refused: true},
		{name: "operator replaced", setup: func(t *testing.T, c *wiredchain.Chain) {
			account.SetDelegatedForTest(1, func(d *account.Delegated) { d.Operator = c.X.Addr.ByteValue })
		}, refused: true},
		{name: "operator change pending, not yet due", setup: func(t *testing.T, c *wiredchain.Chain) {
			account.SetDelegatedForTest(1, func(d *account.Delegated) {
				d.PendingOperator, d.PendingSince = c.X.Addr.ByteValue, c.Tip.GetHeader().Height+1
			})
		}, gate: true},
		{name: "exact lottery fails", forge: func(t *testing.T, c *wiredchain.Chain, bl *blocks.Block) {
			parent, h := c.Tip, bl.GetHeader().Height
			for s := parent.GetBlockTimeStamp() + 1; ; s++ {
				if _, wins := blocks.WinningSecond(parent, bl.GetHeader().DelegatedAccount, h, s, s, 0, bl.GetHeader().Difficulty); !wins {
					c.Restamp(t, bl, parent, s)
					return
				}
			}
		}, gate: true, refused: true},
		{name: "bad header signature", forge: func(t *testing.T, c *wiredchain.Chain, bl *blocks.Block) {
			sig := append([]byte{}, bl.GetHeader().Signature.GetBytes()...)
			sig[len(sig)/2] ^= 0xFF
			forged, err := common.GetSignatureFromBytes(sig, c.Op.Addr)
			if err != nil {
				t.Fatal(err)
			}
			bl.BaseBlock.BaseHeader.Signature = forged
		}, gate: true, refused: true},
		{name: "registry fault", fault: true, gate: true, refused: true},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			c := parityChain(t)
			if row.setup != nil {
				row.setup(t, c)
			}
			bl := c.Seal(t, c.Tip)
			if row.forge != nil {
				row.forge(t, c, &bl)
			}
			raw := make([][]byte, 0, len(bl.TransactionsHashes))
			for _, x := range bl.TransactionsHashes {
				raw = append(raw, x.GetBytes())
			}
			tree, err := transactionsPool.BuildMerkleTree(bl.GetHeader().Height, raw, transactionsPool.GlobalMerkleTree.DB)
			if err != nil {
				t.Fatal(err)
			}
			defer tree.Destroy()
			countBatchCharges(t)
			underFault := func(f func()) {
				if row.fault {
					pubkeys.InvalidatePubKeyCache(c.Op.Addr.GetBytes())
					defer database.FailReadsForTest(common.PubKeyMarshalDBPrefix)()
				}
				f()
			}
			var (
				id       int
				admitted bool
			)
			underFault(func() { id, admitted = fallbackProducer(requestedPeer, bl, c.Tip.GetHeader().Height) })

			common.BlockMutex.Lock()
			defer common.BlockMutex.Unlock()
			var judged bool
			underFault(func() { judged = judgeBatchBlock(requestedPeer, bl, c.Tip) })
			var appErr error
			underFault(func() { appErr = blocks.CheckBlockAndTransferFunds(&bl, c.Tip, tree, false) })
			t.Logf("gate %v (id %d), judged %v; application: %v", admitted, id, judged, appErr)

			if !admitted && (judged || appErr == nil) {
				t.Errorf("parity: the fallback gate refused a block the batch judge (%v) or application (%v) accepts", judged, appErr)
			}
			if admitted != row.gate {
				t.Errorf("gate admitted %v, want %v", admitted, row.gate)
			}
			if admitted && id != 1 {
				t.Errorf("gate's payer %d, want delegated account 1", id)
			}
			if judged == row.refused || (appErr != nil) != row.refused {
				t.Errorf("judged %v, application %v - want refused %v", judged, appErr, row.refused)
			}
		})
	}
}
