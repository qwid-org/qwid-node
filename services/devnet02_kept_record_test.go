package services

import (
	"bytes"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/stretchr/testify/require"
)

// DEVNET-02: a fork rewind that cannot read the kept-suffix record is
// refused. It used to take the failed read for "no record" and write a new
// one over the record naming our original chain, which was then lost.
func TestForkRewindRefusedWhenTheKeptRecordCannotBeRead(t *testing.T) {
	withKeptSuffixChain(t)
	require.True(t, RewindForFork(5, ForkAdoption{Required: 11, ForkBlock: adoptedFork, ForkHeight: 6}))
	adoptBranchBlocks(t, 8)

	restore := database.FailReadsForTest(common.KeptSuffixDBPrefix)
	adopted := RewindForFork(7, ForkAdoption{Required: 9, ForkBlock: []byte{0xBE, 0xEF}, ForkHeight: 8})
	restore()

	m, ok := loadKeptMetaOrLog()
	require.True(t, ok)
	require.Equal(t, int64(10), m.OldTip, "the record naming our original chain was replaced")
	require.False(t, adopted, "a fork rewind went through without reading the kept record")
	require.Equal(t, int64(8), common.GetHeight())
}

// DEVNET-02: a rewind that adopts nothing - the reset after a failed block,
// start-up's - is not refused for an unreadable record (that would stop the
// node); it goes on without extending the record and leaves it as it was.
func TestPlainRewindGoesOnWhenTheKeptRecordCannotBeRead(t *testing.T) {
	withKeptSuffixChain(t)
	require.True(t, RewindForFork(5, ForkAdoption{Required: 11, ForkBlock: adoptedFork, ForkHeight: 6}))

	restore := database.FailReadsForTest(common.KeptSuffixDBPrefix)
	done := ResetAccountsAndBlocksSync(3)
	restore()

	require.True(t, done)
	require.Equal(t, int64(3), common.GetHeight())
	m, ok := loadKeptMetaOrLog()
	require.True(t, ok)
	require.Equal(t, int64(5), m.ForkParent)
}

// threeAtTen rewinds our chain 0..10 for an adopted block B at height 10
// (better than ours at equal height: the record must reach 10 along B) and
// returns our hashes and B.
func threeAtTen(t *testing.T) ([][]byte, blocks.Block) {
	t.Helper()
	ours := withKeptSuffixChain(t)
	parent := common.GetHashFromBytes(ours[9])
	b := linkedBlock(t, 10, parent, 1_000_000_000, 0xB)
	require.True(t, RewindForFork(9, ForkAdoption{Required: 10, ForkBlock: b.BlockHash.GetBytes(), ForkHeight: 10}))
	return ours, b
}

// DEVNET-02: three blocks at one height - ours A, the adopted B, and C. C
// applied at the height after the rewind is not the adopted branch and was
// never compared with A: the record stays, and A comes back when the window
// runs out. It used to be dropped as soon as the height was reached.
func TestKeptSuffixNotDroppedForAThirdBlockAtTheHeight(t *testing.T) {
	ours, b := threeAtTen(t)
	c := linkedBlock(t, 10, common.GetHashFromBytes(ours[9]), 1_000_000_000, 0xC)
	require.False(t, bytes.Equal(c.BlockHash.GetBytes(), b.BlockHash.GetBytes()))
	require.NoError(t, c.StoreBlock())
	common.SetHeight(10)

	t0 := time.Now()
	require.False(t, RestoreKeptSuffixIfDue(t0))
	require.True(t, HasKeptSuffix(), "the kept blocks were dropped for a block that is not the adopted branch's")

	require.True(t, RestoreKeptSuffixIfDue(t0.Add(ForkAdoptionWindow+time.Second)))
	assertOurChain(t, ours)
}

// The adopted block itself at the height drops the record.
func TestKeptSuffixDroppedWhenTheAdoptedBlockReachesTheHeight(t *testing.T) {
	_, b := threeAtTen(t)
	require.NoError(t, b.StoreBlock())
	common.SetHeight(10)

	require.False(t, RestoreKeptSuffixIfDue(time.Now()))
	require.False(t, HasKeptSuffix())
}
