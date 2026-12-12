package services

import (
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/wallet"
	"github.com/stretchr/testify/require"
)

// AUD5-3A-4, design section 3 (DEVNET-02): after a fork rewind the node
// produces no block and sends no own nonce until the adopted branch passes
// the height it must pass; the hold is time-bounded in every branch.

// withHoldHeight runs a hold test at height h, restoring height and hold.
func withHoldHeight(t *testing.T, h int64) {
	t.Helper()
	saved := common.GetHeight()
	t.Cleanup(func() {
		common.SetHeight(saved)
		clearProductionHold()
	})
	common.SetHeight(h)
}

func TestProductionHoldBounds(t *testing.T) {
	require.Equal(t, common.CatchUpGrace, productionHoldGrace)
	require.Equal(t, 2*time.Minute, productionHoldCap)
}

func TestProductionHoldAfterForkRewind(t *testing.T) {
	r := newWiredRun(t, 3)
	t.Cleanup(clearKeptSuffix)
	t.Cleanup(clearProductionHold)
	// The fixture's operator, matured in delegated account 1 (the test
	// node's DELEGATED_ACCOUNT), holds a winning ticket on its own tip:
	// without a hold it may try.
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.MainAddress = r.C.Op.Addr
	savedWallet := wallet.GetActiveWallet()
	wallet.SetActiveWallet(&w)
	t.Cleanup(func() { wallet.SetActiveWallet(savedWallet) })
	require.Equal(t, common.GetDelegatedAccountAddress(1), common.GetDelegatedAccount())
	h := r.Tip()
	// One difficulty per block (stage 3E section 4): the producer's window
	// of five seconds holds a winning one, or a later window does - about a
	// quarter of all seconds win at the floor.
	require.Eventually(t, func() bool { return ProducerMayTry(r.Above[len(r.Above)-1], h+1) }, 2*time.Minute, 250*time.Millisecond,
		"the control: the producer may try without a hold")

	require.True(t, RewindForFork(h-1, ForkAdoption{Required: h + 2, ForkBlock: make([]byte, 32), ForkHeight: h}))
	require.True(t, ProductionHeld(time.Now()))
	require.False(t, ProducerMayTry(r.Above[len(r.Above)-2], h), "a node that just rewound for a fork may produce")
	productionHold.Lock()
	require.Equal(t, h+2, productionHold.required)
	productionHold.Unlock()
}

func TestProductionHoldRenewedByProgress(t *testing.T) {
	withHoldHeight(t, 50)
	now := time.Now()
	startProductionHold(60, now)
	require.True(t, ProductionHeld(now.Add(15*time.Second)))
	common.SetHeight(51) // a block of the adopted branch
	require.True(t, ProductionHeld(now.Add(15*time.Second)))
	require.True(t, ProductionHeld(now.Add(30*time.Second)), "progress did not renew the hold")
	require.True(t, ProductionHeld(now.Add(35*time.Second)))
	require.False(t, ProductionHeld(now.Add(36*time.Second)), "the hold outlived the grace without progress")
	require.False(t, ProductionHeld(now.Add(37*time.Second)), "an ended hold came back")
}

func TestProductionHoldEndsWithoutProgress(t *testing.T) {
	withHoldHeight(t, 50)
	now := time.Now()
	startProductionHold(60, now)
	require.True(t, ProductionHeld(now.Add(productionHoldGrace)))
	require.False(t, ProductionHeld(now.Add(productionHoldGrace+time.Second)))
}

func TestProductionHoldEndsAtRequired(t *testing.T) {
	withHoldHeight(t, 50)
	now := time.Now()
	startProductionHold(53, now)
	common.SetHeight(52)
	require.True(t, ProductionHeld(now.Add(time.Second)))
	common.SetHeight(53)
	require.False(t, ProductionHeld(now.Add(time.Second)), "the hold outlived the required height")
	common.SetHeight(52) // a later rewind below it does not revive the hold
	require.False(t, ProductionHeld(now.Add(2*time.Second)))
}

func TestProductionHoldTwoMinuteCap(t *testing.T) {
	withHoldHeight(t, 50)
	now := time.Now()
	startProductionHold(1_000, now)
	for s := 10; s <= 110; s += 10 {
		common.SetHeight(common.GetHeight() + 1)
		require.True(t, ProductionHeld(now.Add(time.Duration(s)*time.Second)), "at %d s", s)
	}
	require.True(t, ProductionHeld(now.Add(119*time.Second)))
	common.SetHeight(common.GetHeight() + 1)
	require.False(t, ProductionHeld(now.Add(121*time.Second)), "the hold outlived its cap")
}

func TestProductionHoldClearedWithKeptSuffix(t *testing.T) {
	t.Run("restored", func(t *testing.T) {
		r := newWiredRun(t, 3)
		t.Cleanup(clearKeptSuffix)
		t.Cleanup(clearProductionHold)
		require.True(t, RewindForFork(r.P, ForkAdoption{Required: r.Tip() + 1, ForkBlock: make([]byte, 32), ForkHeight: r.P + 1}))
		require.True(t, ProductionHeld(time.Now()))
		require.True(t, RestoreKeptSuffixIfDue(time.Now().Add(ForkAdoptionWindow+time.Minute)))
		require.False(t, HasKeptSuffix())
		require.Equal(t, r.Tip(), common.GetHeight())
		// Height grew below Required: without the clear this is progress.
		require.False(t, ProductionHeld(time.Now()), "the restore left the hold")
	})
	t.Run("dropped", func(t *testing.T) {
		r := newWiredRun(t, 3)
		t.Cleanup(clearKeptSuffix)
		t.Cleanup(clearProductionHold)
		require.True(t, RewindForFork(r.P, ForkAdoption{Required: r.P + 1, ForkBlock: make([]byte, 32), ForkHeight: r.P + 1}))
		// A hold that would still stand at the drop.
		startProductionHold(r.P+100, time.Now())
		// Past our old tip: dropped whatever the branch (no block of the
		// adopted one is stored here, DEVNET-02).
		common.SetHeight(r.Tip() + 1)
		require.False(t, RestoreKeptSuffixIfDue(time.Now()))
		require.False(t, HasKeptSuffix(), "the kept blocks were not dropped")
		require.False(t, ProductionHeld(time.Now()), "the drop left the hold")
	})
}
