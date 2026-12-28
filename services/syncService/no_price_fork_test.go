package syncServices

import (
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/oracles"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/tcpip"
)

// A node of a version without the no-price rule goes on carrying the old
// price. Its block is sound in every other check a node makes before a rewind,
// so it has to be told by its header: this node never rewinds for it, never
// waits for it and charges nobody - and its own next block is applied.
func TestNoRewindForABranchThatStillCarriesAPrice(t *testing.T) {
	logger.InitLogger()
	t.Cleanup(logger.CloseLogger)
	withTempDB(t)
	savedH, savedMax := common.GetHeight(), common.GetHeightMax()
	t.Cleanup(func() { common.SetHeight(savedH); common.SetHeightMax(savedMax); common.ClearVerifiedAhead() })
	from := wiredchain.Base + 3
	t.Cleanup(oracles.SetNoPriceFromForTest(from))
	t.Cleanup(services.SetFruitlessClockForTest(time.Now))
	c := wiredchain.New(t)
	c.Tip.BaseBlock.PriceOracle = 10_000_000
	for c.Tip.GetHeader().Height < from-1 {
		c.Next(t)
	}
	tip, h := c.Tip, from-1

	priced := func() blocks.Block {
		bl := c.SealSibling(t, tip)
		bl.BaseBlock.PriceOracle = tip.BaseBlock.PriceOracle
		c.Reseal(t, &bl)
		return bl
	}
	old, own := priced(), c.SealSibling(t, tip)
	for i := 0; !blocks.BetterAtEqualHeight(old, own, tip); i++ {
		if i == 200 {
			t.Fatal("setup: the priced block never wins")
		}
		old, own = priced(), c.SealSibling(t, tip)
	}
	if old.BaseBlock.PriceOracle == 0 || own.BaseBlock.PriceOracle != 0 {
		t.Fatal("setup: prices")
	}

	withN01Node(t)
	withFreshMissingTx(t)
	withN01Clock(t)
	if statistics.GetStatsManager() == nil {
		statistics.InitStatsManager()
	}
	common.SetHeightMax(h + 5)
	if top, _ := verifiedAheadTop([]blocks.Block{old}, []int64{h + 1}, h); top != h {
		t.Fatal("its header holds this node's production")
	}
	if _, err := wiredchain.ApplyLive(t, own, tip); err != nil {
		t.Fatal(err)
	}
	if v := verifyCompetingBlock(old, h+1); v != forkRefused {
		t.Fatalf("judged %v, want refused without a charge", v)
	}
	for i := 0; i < 5; i++ {
		clearHeaderRequests(requestedPeer)
		recordHeaderRequest(requestedPeer, h, h+6)
		OnMessage(requestedPeer, shMessage(heightsFrom(h, 2), []blocks.Block{tip, old}))
		if got := common.GetHeight(); got != h+1 {
			t.Fatalf("rewound to %d for it", got)
		}
	}
	if tcpip.IsIPBanned(requestedPeer) {
		t.Fatal("the peer is banned for serving its own chain")
	}
}
