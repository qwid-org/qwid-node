package syncServices

import (
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Blocks with sound headers that never apply, served again and again. Seen on
// a four-node network: one of them stopped the honest nodes for good - its
// header held their production, and at equal height they rewound their own
// block for it each time. Every kind of such block, and a new one each time
// (one winning ticket gives any number), costs a node a few attempts and then
// nothing, while a good block of the same producer is still taken.
func TestBlocksThatNeverApplyDoNotStopTheNode(t *testing.T) {
	for _, kind := range []string{"forbidden", "unpayable", "a new variant each time"} {
		t.Run(kind, func(t *testing.T) {
			logger.InitLogger()
			t.Cleanup(logger.CloseLogger)
			withTempDB(t)
			savedH, savedMax := common.GetHeight(), common.GetHeightMax()
			t.Cleanup(func() { common.SetHeight(savedH); common.SetHeightMax(savedMax); common.ClearVerifiedAhead() })
			t.Cleanup(blocks.SetPolicyFeeActivationForTest(1))
			now := time.Now()
			t.Cleanup(services.SetFruitlessClockForTest(func() time.Time { return now }))
			c := wiredchain.New(t)
			if kind == "forbidden" || kind == "a new variant each time" {
				acc := account.GetAccount(c.X.Addr.ByteValue, 0)
				acc.TransactionDelay = 5000
				account.SetAccountForTest(acc)
			}
			c.Next(t)
			tip := c.Tip
			h := tip.GetHeader().Height
			forbidden := func() transactionsDefinition.Transaction {
				tx := c.Tx(t, c.Op.Addr, nil)
				tx.TxData.Amount, tx.GasPrice, tx.GasUsage = 1, 1, 100_000
				switch kind {
				case "unpayable":
					tx.TxData.Amount = 1 << 55
				default:
					tx.GasUsage = common.MaxGasUsage
				}
				c.X.SignTx(t, &tx)
				return tx
			}
			bad := c.SealSibling(t, tip, forbidden())

			withN01Node(t)
			withFreshMissingTx(t)
			withN01Clock(t)
			if statistics.GetStatsManager() == nil {
				statistics.InitStatsManager()
			}
			common.SetHeightMax(h + 5)
			serve := func() {
				clearHeaderRequests(requestedPeer)
				if kind == "a new variant each time" {
					bad = c.SealSibling(t, tip, forbidden())
				}
				c.Repool(t, bad)
				syncBatch(t, []blocks.Block{bad})
			}
			for i := 0; i < 3; i++ {
				serve()
				if got := common.GetHeight(); got != h {
					t.Fatalf("the node is at %d, want %d", got, h)
				}
			}
			serve()
			if top := common.VerifiedAhead(); top != 0 {
				t.Fatalf("its header still holds production, up to %d", top)
			}
			if top, _ := verifiedAheadTop([]blocks.Block{bad}, []int64{h + 1}, h); top != h {
				t.Fatal("its header would hold production again")
			}

			good := c.Seal(t, tip)
			clearHeaderRequests(requestedPeer)
			syncBatch(t, []blocks.Block{good})
			if got := common.GetHeight(); got != h+1 {
				t.Fatalf("a good block of the same producer is not taken: height %d", got)
			}
			if !services.SetAside(1) {
				t.Fatal("one good block ends the pause: it would buy three more bad ones")
			}
			now = now.Add(11 * time.Minute)
			if services.SetAside(1) {
				t.Fatal("the pause does not end")
			}
		})
	}
}

// At equal height, with our own block in place: the node rewinds for a better
// block that never applies, or whose body nobody serves, a few times and then
// keeps its own.
func TestRewindsForADeadBlockEnd(t *testing.T) {
	for _, kind := range []string{"forbidden", "withheld body", "bad signature"} {
		t.Run(kind, func(t *testing.T) {
			logger.InitLogger()
			t.Cleanup(logger.CloseLogger)
			withTempDB(t)
			savedH, savedMax := common.GetHeight(), common.GetHeightMax()
			t.Cleanup(func() { common.SetHeight(savedH); common.SetHeightMax(savedMax); common.ClearVerifiedAhead() })
			t.Cleanup(blocks.SetPolicyFeeActivationForTest(1))
			t.Cleanup(services.SetFruitlessClockForTest(time.Now))
			c := wiredchain.New(t)
			acc := account.GetAccount(c.X.Addr.ByteValue, 0)
			acc.TransactionDelay = 5000
			account.SetAccountForTest(acc)
			c.Next(t)
			tip := c.Tip
			h := tip.GetHeader().Height
			tx := c.Tx(t, c.Op.Addr, nil)
			tx.TxData.Amount, tx.GasPrice, tx.GasUsage = 1, 1, common.MaxGasUsage
			if kind == "bad signature" {
				tx.GasUsage = 100_000
				c.Op.SignTx(t, &tx) // a body X never signed
			} else {
				c.X.SignTx(t, &tx)
			}
			bad := c.SealSibling(t, tip, tx)
			own := c.SealSibling(t, tip)
			for i := 0; !blocks.BetterAtEqualHeight(bad, own, tip); i++ {
				if i == 200 {
					t.Fatal("setup: no block of ours loses to the dead one")
				}
				bad, own = c.SealSibling(t, tip, tx), c.SealSibling(t, tip)
			}
			withN01Node(t)
			withFreshMissingTx(t)
			withN01Clock(t)
			if statistics.GetStatsManager() == nil {
				statistics.InitStatsManager()
			}
			common.SetHeightMax(h + 5)
			serve := func() {
				for _, th := range bad.TransactionsHashes {
					transactionsPool.PoolsTx.DropTransactionByHash(th.GetBytes())
					_ = transactionsDefinition.RemoveTransactionFromDBbyHash(common.TransactionPoolHashesDBPrefix[:], th.GetBytes())
				}
				if kind != "withheld body" {
					c.Repool(t, bad)
				}
				clearHeaderRequests(requestedPeer)
				recordHeaderRequest(requestedPeer, h, h+6)
				OnMessage(requestedPeer, shMessage(heightsFrom(h, 2), []blocks.Block{tip, bad}))
			}
			rewinds := 0
			for i := 0; i < 8; i++ {
				if common.GetHeight() == h {
					if _, err := wiredchain.ApplyLive(t, own, tip); err != nil {
						t.Fatal(err)
					}
				}
				serve() // the rewind
				if common.GetHeight() == h {
					rewinds++
					serve() // the attempt to take it
				}
			}
			t.Logf("%d rewinds", rewinds)
			if rewinds == 0 {
				t.Fatal("setup: the better block is never tried")
			}
			if rewinds > 3 || common.GetHeight() != h+1 {
				t.Fatalf("%d rewinds in 8 rounds, the node is at %d", rewinds, common.GetHeight())
			}
		})
	}
}

// The count itself.
func TestFruitlessCount(t *testing.T) {
	logger.InitLogger()
	t.Cleanup(logger.CloseLogger)
	now := time.Now()
	reset := func() { services.SetFruitlessClockForTest(func() time.Time { return now }) }
	t.Cleanup(services.SetFruitlessClockForTest(time.Now))

	reset() // an honest producer: rewound for, and taken
	for i := 0; i < 20; i++ {
		services.NoteFruitless(7, "rewound for its block")
		services.BlockTaken(7)
	}
	if services.SetAside(7) {
		t.Fatal("an honest producer is set aside")
	}
	reset() // two bad blocks for each good one
	for i := 0; i < 3; i++ {
		services.NoteFruitless(7, "bad")
		services.NoteFruitless(7, "bad")
		services.BlockTaken(7)
	}
	if !services.SetAside(7) || services.SetAside(8) {
		t.Fatal("a good block now and then keeps a bad producer going")
	}
	if !services.PassOver(7, 100+common.SyncedTolerance, 100) || services.PassOver(7, 101+common.SyncedTolerance, 100) {
		t.Fatal("a node far behind passes the network's branch over")
	}

	reset() // holds that run out, one after another
	for i := 0; i < 4; i++ {
		if services.SetAside(9) {
			t.Fatalf("set aside after %d lapsed holds", i-1)
		}
		services.NoteHold(9)
		services.NoteHold(9) // the same hold, armed again higher
		now = now.Add(common.VerifiedAheadTTL)
	}
	if !services.SetAside(9) {
		t.Fatal("three holds ran out and the fourth goes on")
	}
	reset() // held in vain each time, and another producer's live block after it
	for i := 0; i < 3; i++ {
		services.NoteHold(9)
		now = now.Add(common.VerifiedAheadTTL + time.Second)
		services.HoldEnded()
	}
	if !services.SetAside(9) {
		t.Fatal("a live block after each lapsed hold hides it")
	}
	reset() // live blocks arrive in time, however far apart the holds are
	for i := 0; i < 10; i++ {
		services.NoteHold(9)
		now = now.Add(10 * time.Second)
		services.HoldEnded()
		now = now.Add(common.VerifiedAheadTTL)
	}
	if services.SetAside(9) {
		t.Fatal("set aside though its blocks came by the live path")
	}
	reset() // slow bodies, taken in the end
	for i := 0; i < 5; i++ {
		services.NoteHold(9)
		now = now.Add(2 * common.VerifiedAheadTTL)
		services.BlockTaken(9)
	}
	if services.SetAside(9) {
		t.Fatal("set aside for slow bodies")
	}
	reset() // the same, but blocks arrive
	for i := 0; i < 10; i++ {
		services.NoteHold(9)
		services.BlockTaken(5)
		now = now.Add(common.VerifiedAheadTTL)
	}
	if services.SetAside(9) {
		t.Fatal("set aside while the chain advanced")
	}
}

// A node many blocks behind still knows it when the next block's producer is
// set aside, and syncs.
func TestNodeFarBehindSyncsPastASetAsideProducer(t *testing.T) {
	r := syncWiredRun(t, 12)
	t.Cleanup(common.ClearVerifiedAhead)
	t.Cleanup(services.SetFruitlessClockForTest(time.Now))
	for i := 0; i < 3; i++ {
		services.NoteFruitless(1, "bad")
	}
	if top, _ := verifiedAheadTop(r.Above, heightsFrom(r.P+1, 12), r.P); top != r.P+12 {
		t.Fatalf("the verified run of 12 blocks reaches %d, want %d", top, r.P+12)
	}
	syncAbove(t, r, 0, 12)
}
