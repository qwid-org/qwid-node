package services

import (
	"bytes"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/wallet"
)

// TestStartupStopsOnBlockReadFault (HOSTSUPPLY-10): a failed read of a stored
// block during the start-up check stops start-up with its own class
// (startupStopMessage stops the node). It used to read as "inconsistent", and
// start-up rewound below a block it merely could not read.
func TestStartupStopsOnBlockReadFault(t *testing.T) {
	r := newWiredRun(t, 3)
	h := r.Tip()
	savedWallet := wallet.GetActiveWallet()
	empty := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	wallet.SetActiveWallet(&empty) // as restart does: a start-up that goes on activates a wallet
	t.Cleanup(func() { wallet.SetActiveWallet(savedWallet) })
	blocks.InitStateDB()
	tipKey := append(append([]byte{}, common.BlockByHeightDBPrefix[:]...), common.GetByteInt64(h)...)
	// One failed read, the check's: a fault that passes, as a flaky disk's
	// does - a rewind after it would succeed and drop the tip block.
	var failed atomic.Bool
	restore := database.FailReadsWhereForTest(func(key []byte) bool {
		return bytes.Equal(key, tipKey) && failed.CompareAndSwap(false, true)
	})
	got, err := checkMainChain()
	restore()
	require.ErrorIs(t, err, errBlockStoreUnreadable, "start-up went on from height %d (tip %d)", got, h)
	_, stop := startupStopMessage(err)
	require.True(t, stop, "start-up would go on")
	require.Equal(t, h, restart(t), "a start-up with the reads back did not reach the tip")
}
