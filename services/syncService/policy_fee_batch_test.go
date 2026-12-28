package syncServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// One sync batch that starts below the height the fee limits of escrow and
// multisig accounts bind at and ends above it: a node syncing gets the live
// chain's state, and stops before the block that breaks the limit.
func TestSyncBatchAcrossPolicyFeeActivation(t *testing.T) {
	logger.InitLogger()
	t.Cleanup(logger.CloseLogger)
	withTempDB(t)
	savedH, savedMax, savedShift := common.GetHeight(), common.GetHeightMax(), common.ShiftToPastInReset
	t.Cleanup(func() {
		common.SetHeight(savedH)
		common.SetHeightMax(savedMax)
		common.ShiftToPastInReset = savedShift
	})
	start := wiredchain.Base + 2
	t.Cleanup(blocks.SetPolicyFeeActivationForTest(start + 4))
	c := wiredchain.New(t)
	acc := account.GetAccount(c.X.Addr.ByteValue, 0)
	acc.TransactionDelay = 5000
	account.SetAccountForTest(acc)
	c.Next(t)
	c.Next(t)

	const counted = 5 * (99*100_000_000 + 10_000_000) // each fee and its reserve
	dear := func() transactionsDefinition.Transaction {
		tx := c.Tx(t, c.Op.Addr, nil)
		tx.TxData.Amount, tx.GasPrice, tx.GasUsage = 1, 99_000, 100_000
		c.X.SignTx(t, &tx)
		return tx
	}
	var bls []blocks.Block
	for i := 0; i < 8; i++ { // blocks start+1..start+8, the last five bound
		bls = append(bls, c.Next(t, dear()))
	}
	if a := account.GetAccount(c.X.Addr.ByteValue, 0); a.PolicyFeeStart != start+4 || a.PolicyFees != counted {
		t.Fatalf("live: the window starts at %d with %d", a.PolicyFeeStart, a.PolicyFees)
	}
	bad := c.Seal(t, c.Tip, dear())

	withN01Node(t)
	withFreshMissingTx(t)
	withN01Clock(t)
	if statistics.GetStatsManager() == nil {
		statistics.InitStatsManager()
	}
	common.SetHeightMax(start + 20)
	common.ShiftToPastInReset = 1
	services.ResetAccountsAndBlocksSync(start)
	c.Repool(t, bls...)
	c.Repool(t, bad)
	syncBatch(t, append(append([]blocks.Block{}, bls...), bad))
	if h := common.GetHeight(); h > start+8 {
		t.Fatalf("the node synced the block over the limit: height %d", h)
	}
	if common.GetHeight() < start+8 {
		// The batch is dropped whole; the honest part comes again.
		c.Repool(t, bls...)
		clearHeaderRequests(requestedPeer)
		syncBatch(t, bls)
	}
	if h := common.GetHeight(); h != start+8 {
		t.Fatalf("the node is at %d, want %d", h, start+8)
	}
	// bad was sealed on the live chain's state, so its header names that root.
	root, err := blocks.ComputeStateRoot()
	if err != nil {
		t.Fatal(err)
	}
	if live := bad.GetHeader().StateRoot; live != root {
		t.Fatalf("the synced state has the root %x, the live chain's was %x", root.GetBytes(), live.GetBytes())
	}
	if a := account.GetAccount(c.X.Addr.ByteValue, 0); a.PolicyFeeStart != start+4 || a.PolicyFees != counted {
		t.Fatalf("synced: the window starts at %d with %d", a.PolicyFeeStart, a.PolicyFees)
	}
}
