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
	for _, kind := range []string{"forbidden", "unpayable", "bad signature", "a new variant each time"} {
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
				case "bad signature":
				default:
					tx.GasUsage = common.MaxGasUsage
				}
				if kind == "bad signature" {
					c.Op.SignTx(t, &tx)
					tx.TxParam.Sender = c.X.Addr
				} else {
					c.X.SignTx(t, &tx)
				}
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
			if v := verifyCompetingBlock(bad, h+1); v != forkRefused {
				t.Fatalf("at equal height it is judged %v: the node would rewind for it", v)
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
	for _, withheld := range []bool{false, true} {
		t.Run(map[bool]string{false: "forbidden", true: "withheld body"}[withheld], func(t *testing.T) {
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
			var dead []blocks.Block
			for i := 0; i < 12; i++ {
				tx := c.Tx(t, c.Op.Addr, nil)
				tx.TxData.Amount, tx.GasPrice, tx.GasUsage = 1, 1, common.MaxGasUsage
				c.X.SignTx(t, &tx)
				dead = append(dead, c.SealSibling(t, tip, tx))
			}
			own := c.Seal(t, tip)
			var bad *blocks.Block
			for i := range dead {
				if blocks.BetterAtEqualHeight(dead[i], own, tip) {
					bad = &dead[i]
				}
			}
			if bad == nil {
				t.Fatal("setup: none of 12 siblings beats our block")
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
				if !withheld {
					c.Repool(t, *bad)
				}
				clearHeaderRequests(requestedPeer)
				recordHeaderRequest(requestedPeer, h, h+6)
				OnMessage(requestedPeer, shMessage(heightsFrom(h, 2), []blocks.Block{tip, *bad}))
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

// An honest producer whose blocks arrive is never set aside, however often
// the node rewinds for them.
func TestTakenBlocksKeepTheirProducerInGoodStanding(t *testing.T) {
	logger.InitLogger()
	t.Cleanup(logger.CloseLogger)
	t.Cleanup(services.SetFruitlessClockForTest(time.Now))
	for i := 0; i < 20; i++ {
		services.NoteFruitless(7, "rewound for its block")
		services.NoteFruitless(7, "a body with a bad signature")
		if services.SetAside(7) {
			t.Fatal("set aside before the third attempt in a row")
		}
		services.BlockTaken(7)
	}
	for i := 0; i < 3; i++ {
		services.NoteFruitless(7, "rewound for its block")
	}
	if !services.SetAside(7) || services.SetAside(8) {
		t.Fatal("three in a row set aside the account, and only it")
	}
}
