package nonceServices

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/qwid-org/qwid-node/wallet"
)

// AUD5-3A-4 (design sections 2 and 3) on the live path.

// liveChain is the wired chain on a temporary database, with the globals
// it moves restored.
func liveChain(t *testing.T) *wiredchain.Chain {
	t.Helper()
	logger.InitLogger()
	db := &database.BlockchainDB{}
	pdb, err := db.InitPermanent(filepath.Join(t.TempDir(), "blockchain"))
	if err != nil {
		t.Skipf("RocksDB unavailable: %v", err)
	}
	savedDB, savedHeight, savedSyncing := database.MainDB, common.GetHeight(), common.IsSyncing.Load()
	database.MainDB = pdb
	t.Cleanup(func() {
		pdb.Close()
		database.MainDB = savedDB
		common.SetHeight(savedHeight)
		common.IsSyncing.Store(savedSyncing)
		blocks.InitStateDB()
	})
	common.IsSyncing.Store(false)
	return wiredchain.New(t)
}

// scMarkers lists the stored state commit markers (persist points).
func scMarkers(t *testing.T) int {
	t.Helper()
	keys, err := database.MainDB.LoadAllKeys(common.StateCommitDBPrefix[:])
	if err != nil {
		t.Fatal(err)
	}
	return len(keys)
}

// failLiveFunds makes liveBlockFunds change a balance (unless err applied
// nothing) and fail with err, and makes the reset that follows refused.
func failLiveFunds(t *testing.T, c *wiredchain.Chain, err error) {
	t.Helper()
	saved := liveBlockFunds
	liveBlockFunds = func(*blocks.Block, blocks.Block, *transactionsPool.MerkleTree, bool) error {
		defer account.TakeWriterForTest()()

		if blocks.StateChanged(err) {
			account.SetBalance(c.X.Addr.ByteValue, 1) // the block's partial effect
		}
		return err
	}
	t.Cleanup(func() { liveBlockFunds = saved })
	t.Cleanup(blocks.FailStateCommitReadForTest(func(int64) error { return errors.New("injected SC read fault") }))
}

func TestRefusedResetAfterMutationIsFatal(t *testing.T) {
	c := liveChain(t)
	parent := c.Tip
	h := parent.GetHeader().Height
	bl := c.Seal(t, parent)
	before := scMarkers(t)
	fatal := wiredchain.StopOnFatal(t)
	failLiveFunds(t, c, fmt.Errorf("supply"))

	if !wiredchain.RunUntilFatal(func() { applyLiveBlock(&bl, parent, nil, h) }) {
		t.Fatal("a refused reset after a state change did not stop the node")
	}
	if len(*fatal) != 1 {
		t.Fatalf("fatal stops: %q", *fatal)
	}
	m := (*fatal)[0]
	if !strings.HasPrefix(m, fmt.Sprintf("FATAL: the state could not be reset to height %d ", h)) ||
		!strings.Contains(m, "after a failed block: supply") || !strings.HasSuffix(m, blocks.StateFatalStep) {
		t.Fatalf("fatal message: %q", m)
	}
	if got := scMarkers(t); got != before {
		t.Fatalf("persist points: %d, want %d - the half-applied state was persisted", got, before)
	}
	if common.GetHeight() != h {
		t.Fatalf("height %d, want %d", common.GetHeight(), h)
	}
}

func TestRefusedResetBeforeMutationIsNotFatal(t *testing.T) {
	for _, err := range []error{
		fmt.Errorf("%w: sig", blocks.ErrNothingApplied),
		// A local fault at the header check (AUD5-3A-2) applied nothing.
		fmt.Errorf("%w: key record: %w", blocks.ErrLocalStorage, blocks.ErrNothingApplied),
	} {
		t.Run(err.Error(), func(t *testing.T) {
			c := liveChain(t)
			parent := c.Tip
			h := parent.GetHeader().Height
			bl := c.Seal(t, parent)
			before := scMarkers(t)
			fatal := wiredchain.StopOnFatal(t)
			failLiveFunds(t, c, err)
			var applied bool
			if wiredchain.RunUntilFatal(func() { applied = applyLiveBlock(&bl, parent, nil, h) }) || len(*fatal) != 0 {
				t.Fatalf("a refused reset with the state intact stopped the node: %q", *fatal)
			}
			if applied {
				t.Fatal("the failing block was applied")
			}
			if scMarkers(t) != before || common.GetHeight() != h {
				t.Fatal("the node moved")
			}
		})
	}
}

// A local fault after the mutation mark whose reset is refused: the state
// is half applied, so the same stop (the fault is the node's, the stop is
// not a verdict on the block).
func TestRefusedResetAfterLocalFaultMidApplicationIsFatal(t *testing.T) {
	c := liveChain(t)
	parent := c.Tip
	h := parent.GetHeader().Height
	bl := c.Seal(t, parent)
	fatal := wiredchain.StopOnFatal(t)
	failLiveFunds(t, c, fmt.Errorf("%w: token lookup", blocks.ErrLocalStorage))
	if !wiredchain.RunUntilFatal(func() { applyLiveBlock(&bl, parent, nil, h) }) || len(*fatal) != 1 {
		t.Fatalf("fatal stops: %q", *fatal)
	}
}

func TestProductionHoldAfterForkRewind(t *testing.T) {
	c := liveChain(t)
	c.Next(t)
	c.Next(t)
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.MainAddress = c.Op.Addr
	savedWallet := wallet.GetActiveWallet()
	wallet.SetActiveWallet(&w)
	t.Cleanup(func() { wallet.SetActiveWallet(savedWallet) })
	if !mayEmitNonce() {
		t.Fatal("the control: the operator may not emit nonces without a hold")
	}
	h := c.Tip.GetHeader().Height
	if !services.RewindForFork(h-1, services.ForkAdoption{Required: h + 2, ForkBlock: make([]byte, 32), ForkHeight: h}) {
		t.Fatal("the fork rewind was refused")
	}
	// The hold ends at the required height: end it there after the test.
	t.Cleanup(func() {
		saved := common.GetHeight()
		common.SetHeight(h + 2)
		services.ProductionHeld(time.Now())
		common.SetHeight(saved)
	})
	if !services.ProductionHeld(time.Now()) {
		t.Fatal("no hold after the fork rewind")
	}
	if mayEmitNonce() {
		t.Fatal("a node that just rewound for a fork may send its own nonces (attestations included)")
	}
}
