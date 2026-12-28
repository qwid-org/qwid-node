package syncServices

import (
	"errors"
	"fmt"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/statistics"
)

// A producer's block with sound headers and a transaction the rules forbid,
// served again and again: the node refuses it, does not go on holding its
// production for it, never rewinds its own block for it, and takes the next
// good block. Seen on a four-node network: one such block stopped the honest
// nodes for good.
func TestRefusedBlockDoesNotStopTheNode(t *testing.T) {
	logger.InitLogger()
	t.Cleanup(logger.CloseLogger)
	withTempDB(t)
	savedH, savedMax := common.GetHeight(), common.GetHeightMax()
	t.Cleanup(func() { common.SetHeight(savedH); common.SetHeightMax(savedMax); common.ClearVerifiedAhead() })
	t.Cleanup(blocks.SetPolicyFeeActivationForTest(1))
	c := wiredchain.New(t)
	acc := account.GetAccount(c.X.Addr.ByteValue, 0)
	acc.TransactionDelay = 5000
	account.SetAccountForTest(acc)
	c.Next(t)
	tip := c.Tip
	h := tip.GetHeader().Height

	tx := c.Tx(t, c.Op.Addr, nil)
	tx.TxData.Amount, tx.GasPrice, tx.GasUsage = 1, 100_000, common.MaxGasUsage
	c.X.SignTx(t, &tx)
	bad := c.SealSibling(t, tip, tx)

	withN01Node(t)
	withFreshMissingTx(t)
	withN01Clock(t)
	if statistics.GetStatsManager() == nil {
		statistics.InitStatsManager()
	}
	common.SetHeightMax(h + 5)
	serve := func() {
		clearHeaderRequests(requestedPeer)
		c.Repool(t, bad)
		syncBatch(t, []blocks.Block{bad})
		if got := common.GetHeight(); got != h {
			t.Fatalf("the node is at %d, want %d", got, h)
		}
	}
	serve()
	if services.IsRefusedBlock(bad.BlockHash) {
		t.Fatal("one refusal settles it: a fault of the moment would condemn a good block")
	}
	if common.VerifiedAhead() != h+1 {
		t.Fatal("setup: the sound header does not hold production")
	}
	serve()
	if !services.IsRefusedBlock(bad.BlockHash) {
		t.Fatal("the block is refused twice and not remembered")
	}
	for i := 0; i < 3; i++ {
		if top := common.VerifiedAhead(); top != 0 {
			t.Fatalf("the refused block's header still holds production, up to %d", top)
		}
		serve()
	}
	if v := verifyCompetingBlock(bad, h+1); v != forkRefused {
		t.Fatalf("at equal height the refused block is judged %v: the node would rewind for it", v)
	}

	good := c.Seal(t, tip)
	clearHeaderRequests(requestedPeer)
	syncBatch(t, []blocks.Block{good})
	if got := common.GetHeight(); got != h+1 {
		t.Fatalf("a good block is not taken after the refused one: height %d", got)
	}
}

func TestRefusalsThatSayNothingAboutTheBlock(t *testing.T) {
	logger.InitLogger()
	t.Cleanup(logger.CloseLogger)
	hash := common.GetHashFromBytes([]byte("0123456789abcdef0123456789abcde!"))
	for _, err := range []error{nil, fmt.Errorf("x: %w", blocks.ErrLocalStorage), fmt.Errorf("x: %w", &blocks.TxSignatureError{})} {
		for i := 0; i < 5; i++ {
			if services.NoteBlockRefused(hash, err) {
				t.Fatalf("%v condemned the block", err)
			}
		}
	}
	if services.NoteBlockRefused(hash, errors.New("rule")) || !services.NoteBlockRefused(hash, errors.New("rule")) || !services.IsRefusedBlock(hash) {
		t.Fatal("two refusals by a rule settle it, not one")
	}
}
