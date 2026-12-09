package services

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/wallet"
	"github.com/stretchr/testify/require"
)

// AUD5-3E-4 fix round 1 (minor 2): a producer that cannot derive its next
// block's difficulty does not try, and says why - at most once a minute,
// since ProducerMayTry runs every second.
func TestProducerMayTryLogsDifficultyFault(t *testing.T) {
	r := newWiredRun(t, 3)
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.MainAddress = r.C.Op.Addr
	savedWallet := wallet.GetActiveWallet()
	wallet.SetActiveWallet(&w)
	t.Cleanup(func() { wallet.SetActiveWallet(savedWallet) })
	savedLog := lastProducerDifficultyLog.Load()
	lastProducerDifficultyLog.Store(0)
	t.Cleanup(func() { lastProducerDifficultyLog.Store(savedLog) })

	// A tip that is not our stored block: its difficulty cannot be derived.
	tip := r.Above[len(r.Above)-1]
	tip.BlockHash = common.EmptyHash()
	require.False(t, ProducerMayTry(tip, r.Tip()+1), "a producer tried without a difficulty")
	first := lastProducerDifficultyLog.Load()
	require.NotZero(t, first, "the refusal was not logged")
	require.False(t, ProducerMayTry(tip, r.Tip()+1))
	require.Equal(t, first, lastProducerDifficultyLog.Load(), "logged twice within a minute")
}
