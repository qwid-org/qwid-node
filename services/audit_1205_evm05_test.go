package services

import (
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/stretchr/testify/require"
)

// Audit 2026-12-05 EVM-05: a block application that has written state and
// then panics comes back as an error, and the caller's failure path resets
// the state to the parent. The kept-suffix re-application is the caller here:
// the substituted application writes a balance, then panics inside
// blocks.CheckBlockAndTransferFunds (a nil block, read first).
func TestPanicAfterStateWriteResetsToParent(t *testing.T) {
	withKeptSuffixChain(t)
	holder := [common.AddressLength]byte{1, 2, 3}
	RewindForFork(5, ForkAdoption{Required: 11, ForkBlock: adoptedFork})
	require.Equal(t, int64(5), common.GetHeight())
	parentBalance := account.GetBalance(holder)
	require.NotZero(t, parentBalance)

	applyKeptBlock = func(bl *blocks.Block, parent blocks.Block) error {
		defer account.TakeWriterForTest()()

		account.SetBalance(holder, 0) // the block's partial effect
		return blocks.CheckBlockAndTransferFunds(nil, parent, nil, false)
	}
	require.NotPanics(t, func() {
		RestoreKeptSuffixIfDue(time.Now().Add(ForkAdoptionWindow + time.Minute))
	})

	require.Equal(t, int64(5), common.GetHeight(), "the height is the parent's")
	require.Equal(t, parentBalance, account.GetBalance(holder), "the state is the parent's")
}
