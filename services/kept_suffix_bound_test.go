package services

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/stretchr/testify/require"
)

// Two fork rewinds in a row. The first keeps our chain under a record whose
// old tip is T. A later fork whose common ancestor lies more than
// MaxForkRewindDepth below T must be refused with that record and our chain
// untouched. One whose ancestor is within the bound is re-targeted, and the
// height to pass stays T.
func TestSecondForkPastKeptOldTipIsRefused(t *testing.T) {
	top := common.MaxForkRewindDepth + 2
	withKeptSuffixChainTop(t, top)

	require.True(t, RewindForFork(top-1, ForkAdoption{Required: top + 1, ForkBlock: adoptedFork, ForkHeight: top}))
	m, ok := loadKeptMetaOrLog()
	require.True(t, ok)
	require.Equal(t, top, m.OldTip)
	require.Equal(t, top-1, common.GetHeight())
	require.Less(t, common.GetHeight(), m.OldTip)

	// Ancestor exactly MaxForkRewindDepth below T: still adopted, and the
	// record is re-targeted at the new branch. The old tip stays T.
	within := top - common.MaxForkRewindDepth
	second := bytes.Repeat([]byte{0xB2}, common.HashLength)
	require.True(t, RewindForFork(within, ForkAdoption{Required: top, ForkBlock: second, ForkHeight: within + 1}))
	m, ok = loadKeptMetaOrLog()
	require.True(t, ok)
	require.Equal(t, top, m.OldTip, "re-targeting keeps the original old tip")
	require.Equal(t, within+1, m.ForkHeight)
	require.True(t, bytes.Equal(fixedHash(second), m.ForkBlock))
	require.Equal(t, within, m.ForkParent)
	require.Equal(t, within, common.GetHeight())
	require.True(t, HasKeptSuffix())

	kept := m
	height := common.GetHeight()
	atTip, err := blocks.LoadHashOfBlock(height)
	require.NoError(t, err)
	_, err = blocks.LoadBlock(height + 1)
	require.Error(t, err)

	// From this tip, still below T, an ancestor more than MaxForkRewindDepth
	// below T would let the kept blocks come back after a caller had already
	// seen them as gone. The rewind is refused.
	tooDeep := top - common.MaxForkRewindDepth - 1
	refused := bytes.Repeat([]byte{0xB3}, common.HashLength)
	require.False(t, RewindForFork(tooDeep, ForkAdoption{Required: top, ForkBlock: refused, ForkHeight: tooDeep + 1}),
		"a fork whose ancestor is more than %d below the kept old tip %d was adopted", common.MaxForkRewindDepth, top)
	require.True(t, HasKeptSuffix())
	m, ok = loadKeptMetaOrLog()
	require.True(t, ok)
	require.Equal(t, kept.OldTip, m.OldTip)
	require.Equal(t, kept.ForkParent, m.ForkParent)
	require.Equal(t, kept.ForkHeight, m.ForkHeight)
	require.True(t, bytes.Equal(kept.ForkBlock, m.ForkBlock))
	require.Equal(t, height, common.GetHeight())
	got, err := blocks.LoadHashOfBlock(height)
	require.NoError(t, err)
	require.True(t, bytes.Equal(atTip, got), "our chain changed")
	_, err = blocks.LoadBlock(height + 1)
	require.Error(t, err)
	require.False(t, IsAbandonedFork(refused))
}

// A fork rewind taken after our chain has already passed the kept record's
// old tip must not revive that record. It starts a new one whose old tip is
// the tip we are leaving.
func TestForkRewindPastKeptOldTipStartsNewRecord(t *testing.T) {
	withKeptSuffixChain(t)

	require.True(t, RewindForFork(5, ForkAdoption{Required: 11, ForkBlock: adoptedFork, ForkHeight: 6}))
	m, ok := loadKeptMetaOrLog()
	require.True(t, ok)
	require.Equal(t, int64(10), m.OldTip)

	adoptBranchBlocks(t, 12)
	tip, err := blocks.LastHeightStoredInBlocks()
	require.NoError(t, err)
	require.Greater(t, tip, m.OldTip)
	require.True(t, HasKeptSuffix(), "the record is still live until a rewind or a settle drops it")

	second := bytes.Repeat([]byte{0xAB}, common.HashLength)
	require.True(t, RewindForFork(tip-1, ForkAdoption{Required: tip + 1, ForkBlock: second, ForkHeight: tip}))
	m, ok = loadKeptMetaOrLog()
	require.True(t, ok)
	require.Equal(t, tip, m.OldTip, "the new record's old tip is the tip this rewind left")
	require.True(t, bytes.Equal(fixedHash(second), m.ForkBlock))
	require.True(t, HasKeptSuffix())
}
