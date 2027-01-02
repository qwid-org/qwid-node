package syncServices

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// R2-NETWORK-01 / R4-CONSENSUS-02 (fix plan 03): every block of a sync
// batch is judged by the live producer rules on its parent state before it
// is applied - not only the block at our height+1. A refusal stops the
// batch with no reset and keeps the blocks applied before it.

var fixplan03Resets []int64

func init() {
	services.RegisterRewindHook(func(h int64) { fixplan03Resets = append(fixplan03Resets, h) })
}

// countBatchCharges counts the sync handler's charges (penalizePeer).
func countBatchCharges(t *testing.T) *int {
	t.Helper()
	n := 0
	saved := penalizePeer
	penalizePeer = func([4]byte) { n++ }
	t.Cleanup(func() { penalizePeer = saved })
	return &n
}

// TestStrangerBehindHonestBlockStopsBeforeApplication: a batch whose block
// at P+1 is honest and whose block at P+2 is the honest one re-signed by X,
// a registered key that operates nothing, naming itself operator (same
// body, our state root after P+1). P+1 is applied and persisted, P+2 never
// reaches application, nothing is reset. Before P+1 is applied our state is
// not P+2's parent state, so nobody is charged; served again above P+1, P+2 is
// judged on it and the server charged once.
func TestStrangerBehindHonestBlockStopsBeforeApplication(t *testing.T) {
	r := syncWiredRun(t, 2)
	stranger := r.C.X
	forged := r.Above[1]
	forged.BaseBlock.BaseHeader.OperatorAccount = stranger.Addr
	wiredchain.ResealBy(t, &forged, stranger)

	charges := countBatchCharges(t)
	applied := 0
	savedApply := applyBlockFunds
	applyBlockFunds = func(b *blocks.Block, p blocks.Block, mt *transactionsPool.MerkleTree, c bool) error {
		applied++
		return savedApply(b, p, mt, c)
	}
	t.Cleanup(func() { applyBlockFunds = savedApply })

	r.C.Repool(t, r.Above...)
	fixplan03Resets = nil
	syncBatch(t, []blocks.Block{r.Above[0], forged})

	if applied != 1 {
		t.Errorf("applyBlockFunds ran %d time(s), want 1 (P+1 only)", applied)
	}
	if len(fixplan03Resets) != 0 {
		t.Errorf("resets %v, want none", fixplan03Resets)
	}
	if h := common.GetHeight(); h != r.P+1 {
		t.Errorf("height %d, want P+1 = %d", h, r.P+1)
	}
	if !batchSCStored(t, r.P+1) {
		t.Errorf("P+1 = %d is not a persist point", r.P+1)
	}
	if *charges != 0 {
		t.Errorf("the batch server was charged %d time(s) before P+1 was applied, want 0", *charges)
	}
	syncBatch(t, []blocks.Block{forged})
	if applied != 1 || *charges != 1 || common.GetHeight() != r.P+1 {
		t.Errorf("P+2 served above P+1: applied %d, charged %d, height %d; want 1, 1 and %d", applied, *charges, common.GetHeight(), r.P+1)
	}
}

// TestBatchJudgeLocalFaultKeepsPrefix: the key registry cannot be read
// while the batch judges its block at P+2 - the batch stops there, nobody
// is charged, nothing is reset and P+1 is applied and persisted.
func TestBatchJudgeLocalFaultKeepsPrefix(t *testing.T) {
	r := syncWiredRun(t, 2)
	charges := countBatchCharges(t)
	saved := judgeBatchBlock
	judgeBatchBlock = func(addr [4]byte, b, parent blocks.Block) bool {
		if b.GetHeader().Height != r.P+2 {
			return saved(addr, b, parent)
		}
		pubkeys.InvalidatePubKeyCache(r.C.Op.Addr.GetBytes())
		defer database.FailReadsForTest(common.PubKeyMarshalDBPrefix)()
		return saved(addr, b, parent)
	}
	t.Cleanup(func() { judgeBatchBlock = saved })

	r.C.Repool(t, r.Above...)
	fixplan03Resets = nil
	syncBatch(t, r.Above)

	if h := common.GetHeight(); h != r.P+1 || !batchSCStored(t, r.P+1) {
		t.Errorf("height %d (persist point at P+1: %v), want P+1 = %d persisted", h, batchSCStored(t, r.P+1), r.P+1)
	}
	if len(fixplan03Resets) != 0 || *charges != 0 {
		t.Errorf("resets %v, charges %d - want none", fixplan03Resets, *charges)
	}
}

// parityChain is wiredchain.New on a temporary database: Op operates
// delegated account 1, X is a registered key without stake.
func parityChain(t *testing.T) *wiredchain.Chain {
	t.Helper()
	logger.InitLogger()
	t.Cleanup(logger.CloseLogger)
	withTempDB(t)
	savedH := common.GetHeight()
	t.Cleanup(func() { common.SetHeight(savedH) })
	return wiredchain.New(t)
}

// stakeAndOperate stakes amount for staker into delegated account n at
// height and makes it the account's operator at once (no stake there
// before), as wiredchain.New does for Op.
func stakeAndOperate(t *testing.T, staker [common.AddressLength]byte, n int, amount, height int64) {
	t.Helper()
	defer account.TakeWriterForTest()()
	account.SetAccountForTest(account.Account{Address: staker, Balance: 2 * amount})
	if err := account.Stake(staker, n, amount, height, 1, true); err != nil {
		t.Fatal(err)
	}
	account.RecordTouchedOperatorCandidates(height)
	for _, m := range account.PromoteDueOperators(height) {
		account.ClearRandCommit(m)
	}
	account.ResetOperatorTriggers()
}

// TestBatchJudgementEqualsApplication (fix plan 03's parity test): on one
// state - the block's parent, our tip - judgeBatchBlock refuses exactly the
// blocks blocks.CheckBlockAndTransferFunds refuses for a producer, lottery
// or header-signature reason (application judges the operator and
// eligibility after its mutation mark, by the same functions), and it
// charges the server per rulings R15/R16: a bad header signature always,
// another refusal only on our state root, a local fault never.
func TestBatchJudgementEqualsApplication(t *testing.T) {
	otherRoot := func(t *testing.T, c *wiredchain.Chain, bl *blocks.Block) {
		bl.BaseBlock.BaseHeader.StateRoot = common.Hash{0xD1}
		c.Reseal(t, bl)
	}
	stranger := func(t *testing.T, c *wiredchain.Chain, bl *blocks.Block) {
		bl.BaseBlock.BaseHeader.OperatorAccount = c.X.Addr
		wiredchain.ResealBy(t, bl, c.X)
	}
	var k *wiredchain.Key
	rows := []struct {
		name    string
		setup   func(*testing.T, *wiredchain.Chain) // state changes before the block is sealed
		forge   func(*testing.T, *wiredchain.Chain, *blocks.Block)
		fault   bool
		refused bool
		ourRoot bool
		charges int
	}{
		{name: "honest", ourRoot: true},
		{name: "stranger operator", forge: stranger, refused: true, ourRoot: true, charges: 1},
		{name: "stranger operator, another root", forge: func(t *testing.T, c *wiredchain.Chain, bl *blocks.Block) {
			otherRoot(t, c, bl)
			stranger(t, c, bl)
		}, refused: true, charges: 0},
		{name: "outside the top 128", setup: func(t *testing.T, c *wiredchain.Chain) {
			for n := 2; n <= account.MaxActiveStakingNodes+1; n++ {
				stakeAndOperate(t, [common.AddressLength]byte{0xEE, byte(n)}, n, common.MinStakingForNode+1, c.Tip.GetHeader().Height)
			}
		}, refused: true, ourRoot: true, charges: 1},
		{name: "immature stake", setup: func(t *testing.T, c *wiredchain.Chain) {
			k = wiredchain.NewKey(t)
			stakeAndOperate(t, k.Addr.ByteValue, 2, common.MinStakingForNode, c.Tip.GetHeader().Height)
		}, forge: func(t *testing.T, c *wiredchain.Chain, bl *blocks.Block) {
			parent, h := c.Tip, bl.GetHeader().Height
			addr := common.GetDelegatedAccountAddress(2)
			ts, ok := blocks.WinningSecond(parent, addr, h, parent.GetBlockTimeStamp()+1, parent.GetBlockTimeStamp()+1_000_000, 0, bl.GetHeader().Difficulty)
			if !ok {
				t.Fatal("no winning second for delegated account 2")
			}
			bl.BaseBlock.BaseHeader.DelegatedAccount, bl.BaseBlock.BaseHeader.OperatorAccount = addr, k.Addr
			bl.BaseBlock.BlockTimeStamp = ts
			bl.BaseBlock.BaseHeader.SignatureMessage = blocks.NonceMessage(ts, addr, parent, h)
			wiredchain.ResealBy(t, bl, k)
		}, refused: true, ourRoot: true, charges: 1},
		{name: "exact lottery fails", forge: func(t *testing.T, c *wiredchain.Chain, bl *blocks.Block) {
			parent, h := c.Tip, bl.GetHeader().Height
			for s := parent.GetBlockTimeStamp() + 1; ; s++ {
				if _, wins := blocks.WinningSecond(parent, bl.GetHeader().DelegatedAccount, h, s, s, 0, bl.GetHeader().Difficulty); !wins {
					c.Restamp(t, bl, parent, s)
					return
				}
			}
		}, refused: true, ourRoot: true, charges: 1},
		{name: "bad header signature, another root", forge: func(t *testing.T, c *wiredchain.Chain, bl *blocks.Block) {
			otherRoot(t, c, bl)
			sig := append([]byte{}, bl.GetHeader().Signature.GetBytes()...)
			sig[len(sig)/2] ^= 0xFF
			forged, err := common.GetSignatureFromBytes(sig, c.Op.Addr)
			if err != nil {
				t.Fatal(err)
			}
			bl.BaseBlock.BaseHeader.Signature = forged
		}, refused: true, charges: 1},
		{name: "local fault", fault: true, refused: true, ourRoot: true, charges: 0},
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
			charges := countBatchCharges(t)

			common.BlockMutex.Lock()
			defer common.BlockMutex.Unlock()
			underFault := func(f func()) {
				if row.fault {
					pubkeys.InvalidatePubKeyCache(c.Op.Addr.GetBytes())
					defer database.FailReadsForTest(common.PubKeyMarshalDBPrefix)()
				}
				f()
			}
			var judged bool
			underFault(func() { judged = judgeBatchBlock(requestedPeer, bl, c.Tip) })
			var appErr error
			underFault(func() { appErr = blocks.CheckBlockAndTransferFunds(&bl, c.Tip, tree, false) })
			t.Logf("judged %v, charges %d; application: %v", judged, *charges, appErr)

			if judged == row.refused {
				t.Errorf("judgeBatchBlock accepted %v, want %v", judged, !row.refused)
			}
			if (appErr != nil) != row.refused {
				t.Errorf("application error %v, want refused %v", appErr, row.refused)
			}
			if !judged && appErr == nil {
				t.Error("parity: the batch judge refused a block application accepts")
			}
			if row.refused && row.ourRoot && errors.Is(appErr, blocks.ErrStateRootMismatch) {
				t.Errorf("application stopped at the state root, not at the rule judged: %v", appErr)
			}
			if row.fault && !errors.Is(appErr, blocks.ErrLocalStorage) {
				t.Errorf("application under the registry fault: %v, want a local fault", appErr)
			}
			if *charges != row.charges {
				t.Errorf("charged %d time(s), want %d", *charges, row.charges)
			}
		})
	}
}
