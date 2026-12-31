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
				// Both hold the same ticket; the reward share changes our hash.
				own.BaseBlock.RewardPercentage = int16(101 + i)
				c.Reseal(t, &own)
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
	id := func(i int) common.Hash { return common.Hash{1, byte(i)} }
	other := func(i int) common.Hash { return common.Hash{2, byte(i)} }

	reset() // an honest producer: rewound for, twice for some blocks, and taken
	for i := 0; i < 20; i++ {
		services.NoteFruitless(7, id(i), "rewound for its block")
		if i%2 == 0 {
			services.NoteFruitless(7, id(i), "rewound for its block")
		}
		services.BlockTaken(7, id(i), int64(i))
	}
	if services.SetAside(7) {
		t.Fatal("an honest producer is set aside")
	}
	reset() // a good block for each bad one
	for i := 0; i < 3; i++ {
		services.NoteFruitless(7, id(i), "bad")
		services.BlockTaken(7, other(i), int64(i))
	}
	if !services.SetAside(7) || services.SetAside(8) {
		t.Fatal("a good block for each bad one keeps a bad producer going")
	}
	if !services.PassOver(7, 100+common.SyncedTolerance, 100) || services.PassOver(7, 101+common.SyncedTolerance, 100) {
		t.Fatal("a node far behind passes the network's branch over")
	}

	reset() // holds that run out, one after another
	for i := 0; i < 4; i++ {
		if services.SetAside(9) {
			t.Fatalf("set aside after %d lapsed holds", i-1)
		}
		services.NoteHold(9, id(i), 10)
		services.NoteHold(9, id(i), 10) // the same hold, armed again higher
		now = now.Add(common.VerifiedAheadTTL)
	}
	if !services.SetAside(9) {
		t.Fatal("three holds ran out and the fourth goes on")
	}
	reset() // the same block waited for again and again
	for i := 0; i < 3; i++ {
		services.NoteHold(9, id(1), 10)
		now = now.Add(common.VerifiedAheadTTL)
	}
	services.SettleHold()
	if !services.SetAside(9) {
		t.Fatal("a second wait for the same block is not counted")
	}
	reset() // held in vain each time, and another producer's block after it
	for i := 0; i < 3; i++ {
		services.NoteHold(9, id(i), int64(i))
		now = now.Add(common.VerifiedAheadTTL + time.Second)
		services.BlockTaken(5, other(i), int64(i))
	}
	if !services.SetAside(9) || services.SetAside(5) {
		t.Fatal("a block after each lapsed hold hides it")
	}
	reset() // held in vain for less, and another block of its own in the end
	for i := 0; i < 3; i++ {
		services.NoteHold(9, id(i), int64(i))
		now = now.Add(80 * time.Second)
		services.BlockTaken(9, other(i), int64(i))
	}
	if !services.SetAside(9) {
		t.Fatal("a good block just before each hold runs out hides it")
	}
	reset() // one bad block, waited for and refused, is one attempt
	for i := 0; i < 2; i++ {
		services.NoteHold(9, id(i), 10)
		services.NoteFruitless(9, id(i), "bad")
		now = now.Add(common.VerifiedAheadTTL)
		services.SettleHold()
	}
	if services.SetAside(9) {
		t.Fatal("a refused block is counted again for the wait before it")
	}
	reset() // other producers' blocks arrive in time, however far apart the holds are
	for i := 0; i < 10; i++ {
		services.NoteHold(9, id(i), int64(i))
		now = now.Add(10 * time.Second)
		services.BlockTaken(5, other(i), int64(i))
		now = now.Add(common.VerifiedAheadTTL)
	}
	if services.SetAside(9) {
		t.Fatal("set aside though the chain advanced in time")
	}
	reset() // slow bodies, taken in the end
	for i := 0; i < 5; i++ {
		services.NoteHold(9, id(i), int64(i))
		now = now.Add(2 * common.VerifiedAheadTTL)
		services.SettleHold()
		services.BlockTaken(9, id(i), int64(i))
	}
	if services.SetAside(9) {
		t.Fatal("set aside for slow bodies")
	}
	reset() // a rewind in between: its next block taken is of another height
	for i := 0; i < 5; i++ {
		services.NoteHold(9, id(i), 10)
		services.BlockTaken(9, other(i), 9)
	}
	if services.SetAside(9) {
		t.Fatal("set aside for a block of another height")
	}
}

// A producer that follows each bad block with a good one is set aside all the
// same: whether the bad one is refused or its bodies are withheld, and whether
// the good one comes before or after the wait runs out (review of 4e2ed16c).
func TestGoodBlocksDoNotPayForBadOnes(t *testing.T) {
	for _, c := range []struct {
		name     string
		withheld bool
		wait     time.Duration
	}{
		{"refused, good block at once", false, time.Second},
		{"refused, good block after the wait", false, 95 * time.Second},
		{"bodies withheld, good block before the wait runs out", true, 80 * time.Second},
		{"bodies withheld, good block after it ran out", true, 95 * time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			logger.InitLogger()
			t.Cleanup(logger.CloseLogger)
			withTempDB(t)
			savedH, savedMax, savedSync := common.GetHeight(), common.GetHeightMax(), common.IsSyncing.Load()
			t.Cleanup(func() {
				common.SetHeight(savedH)
				common.SetHeightMax(savedMax)
				common.IsSyncing.Store(savedSync)
				common.ClearVerifiedAhead()
			})
			t.Cleanup(blocks.SetPolicyFeeActivationForTest(1))
			chain := wiredchain.New(t)
			acc := account.GetAccount(chain.X.Addr.ByteValue, 0)
			acc.TransactionDelay = 5000
			account.SetAccountForTest(acc)
			chain.Next(t)
			withN01Node(t)
			withFreshMissingTx(t)
			clock := withN01Clock(t)
			t.Cleanup(services.SetFruitlessClockForTest(clock.Now))
			if statistics.GetStatsManager() == nil {
				statistics.InitStatsManager()
			}
			tip, held := chain.Tip, 0
			for i := 1; i <= 6; i++ {
				common.IsSyncing.Store(false)
				h := common.GetHeight()
				common.SetHeightMax(h + 5)
				tx := chain.Tx(t, chain.Op.Addr, nil)
				tx.TxData.Amount, tx.GasPrice, tx.GasUsage = 1, 1, common.MaxGasUsage
				chain.X.SignTx(t, &tx)
				bad := chain.SealSibling(t, tip, tx)
				if c.withheld {
					for _, th := range bad.TransactionsHashes {
						transactionsPool.PoolsTx.DropTransactionByHash(th.GetBytes())
						_ = transactionsDefinition.RemoveTransactionFromDBbyHash(common.TransactionPoolHashesDBPrefix[:], th.GetBytes())
					}
				} else {
					chain.Repool(t, bad)
				}
				clearHeaderRequests(requestedPeer)
				syncBatch(t, []blocks.Block{bad})
				if common.GetHeight() != h {
					t.Fatal("setup: the bad block applies")
				}
				if common.IsSyncing.Load() {
					held++
				}
				clock.advance(c.wait)
				good := chain.Seal(t, tip)
				clearHeaderRequests(requestedPeer)
				syncBatch(t, []blocks.Block{good})
				if common.GetHeight() != h+1 {
					t.Fatalf("round %d: the good block is not taken", i)
				}
				tip = good
				if i >= 3 && !services.SetAside(1) {
					t.Fatalf("not set aside after %d bad blocks", i)
				}
			}
			if c.withheld && held != 3 || !c.withheld && held != 0 {
				t.Fatalf("production held for %d bad blocks", held)
			}
		})
	}
}

// A node many blocks behind still knows it when the next block's producer is
// set aside, and syncs.
func TestNodeFarBehindSyncsPastASetAsideProducer(t *testing.T) {
	r := syncWiredRun(t, 12)
	t.Cleanup(common.ClearVerifiedAhead)
	t.Cleanup(services.SetFruitlessClockForTest(time.Now))
	for i := 0; i < 3; i++ {
		services.NoteFruitless(1, common.Hash{1}, "bad")
	}
	if top, _ := verifiedAheadTop(r.Above, heightsFrom(r.P+1, 12), r.P); top != r.P+12 {
		t.Fatalf("the verified run of 12 blocks reaches %d, want %d", top, r.P+12)
	}
	syncAbove(t, r, 0, 12)
}

// The third lapsed hold for a producer is counted when new verified headers
// arrive. It must not take their record: they prove that this node is behind,
// whoever made them (audit 2026-12-28 AUD-01).
func TestLapsedHoldDoesNotTakeTheNewRecord(t *testing.T) {
	for _, c := range []struct {
		name   string
		same   bool // the new headers are of the producer waited for in vain
		n      int
		behind bool
	}{
		{"another producer's longer branch", false, int(common.SyncedTolerance) + 1, true},
		{"the same producer's longer branch", true, int(common.SyncedTolerance) + 1, true},
		{"the same producer's single header", true, 1, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
			withN01Node(t)
			withFreshMissingTx(t)
			clock := withN01Clock(t)
			t.Cleanup(services.SetFruitlessClockForTest(clock.Now))
			batch := aheadBatch(t, k, chain[60], c.n)
			vain := producerAccount(batch[0])
			if !c.same {
				vain++
			}
			services.NoteFruitless(vain, common.Hash{1}, "bad")
			services.NoteFruitless(vain, common.Hash{1}, "bad")
			common.SetVerifiedAheadOf(vain, common.Hash{2}, clock.Now(), 61, clock.Now().Add(common.VerifiedAheadTTL))
			services.NoteHold(vain, common.Hash{2}, 61)
			clock.advance(common.VerifiedAheadTTL + time.Second)
			if services.SetAside(vain) || common.VerifiedAhead() != 0 {
				t.Fatal("setup: the hold must have run out, uncounted")
			}

			peer := freshPeer(t)
			recordHeaderRequest(peer, 60, 70)
			OnMessage(peer, shMessage(heightsFrom(61, c.n), batch))

			if !services.SetAside(vain) {
				t.Fatal("the third lapsed hold was not counted")
			}
			want := int64(0)
			if c.behind {
				want = 60 + int64(c.n)
			}
			if got := common.VerifiedAhead(); got != want || common.IsBehindNetwork() != c.behind || common.IsSyncing.Load() != c.behind {
				t.Fatalf("verified ahead %d (want %d), behind %v, syncing %v", got, want, common.IsBehindNetwork(), common.IsSyncing.Load())
			}
		})
	}
}

// The same when a block arrives after another producer's longer branch took
// the record over from the header waited for.
func TestBlockAfterALapsedHoldKeepsAnotherProducersRecord(t *testing.T) {
	clock := withN01Clock(t)
	h := common.GetHeight()
	t.Cleanup(func() { common.SetHeight(h) })
	t.Cleanup(services.SetFruitlessClockForTest(clock.Now))
	arm := func(n int, top int64) {
		common.SetVerifiedAheadOf(n, common.Hash{byte(n)}, clock.Now(), top, clock.Now().Add(common.VerifiedAheadTTL))
		services.NoteHold(n, common.Hash{byte(n)}, 101)
	}
	for _, c := range []struct {
		by  int
		top int64
		out int64
	}{{6, 120, 120}, {6, 103, 103}, {5, 120, 120}, {5, 103, 0}} {
		services.SetFruitlessClockForTest(clock.Now)
		common.ClearVerifiedAhead()
		common.SetHeight(100)
		services.NoteFruitless(5, common.Hash{1}, "bad")
		services.NoteFruitless(5, common.Hash{1}, "bad")
		arm(5, 101)
		clock.advance(60 * time.Second)
		arm(c.by, c.top)
		clock.advance(31 * time.Second)
		common.SetHeight(101)
		services.BlockTaken(7, common.Hash{7}, 101)
		if !services.SetAside(5) || services.SetAside(6) {
			t.Fatalf("%+v: set aside: 5 %v, 6 %v", c, services.SetAside(5), services.SetAside(6))
		}
		if got := common.VerifiedAhead(); got != c.out {
			t.Fatalf("%+v: the record is at %d", c, got)
		}
	}
}

// Headers refused for another producer's record - as high, while our height
// stands still - hold nothing: the wait is charged to the producer whose
// record stands, not to theirs.
func TestWaitIsChargedToTheProducerWhoseRecordStands(t *testing.T) {
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	withN01Node(t)
	withFreshMissingTx(t)
	clock := withN01Clock(t)
	t.Cleanup(services.SetFruitlessClockForTest(clock.Now))
	batch := aheadBatch(t, k, chain[60], 1)
	theirs := producerAccount(batch[0])
	holder := theirs + 1
	for _, n := range []int{theirs, holder} {
		services.NoteFruitless(n, common.Hash{1}, "bad")
		services.NoteFruitless(n, common.Hash{1}, "bad")
	}
	common.SetVerifiedAheadOf(holder, common.Hash{2}, clock.Now(), 61, clock.Now().Add(common.VerifiedAheadTTL))

	peer := freshPeer(t)
	recordHeaderRequest(peer, 60, 70)
	OnMessage(peer, shMessage(heightsFrom(61, 1), batch))
	if n, _, live := common.VerifiedAheadOf(); !live || n != holder {
		t.Fatalf("setup: the record is of account %d (live %v), want %d", n, live, holder)
	}
	clock.advance(common.VerifiedAheadTTL + time.Second)
	services.SettleHold()
	if services.SetAside(theirs) || !services.SetAside(holder) {
		t.Fatalf("the lapsed wait was charged to the wrong producer: theirs %v, the holder's %v", services.SetAside(theirs), services.SetAside(holder))
	}
}
