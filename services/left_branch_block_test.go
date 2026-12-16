package services

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/stretchr/testify/require"
)

// SYNC-LB1: after a fork rewind toward a longer branch, the block the rewind
// removed at the fork height is refused from sync until the adopted branch
// advances or the record restores it - other blocks at that height are not.
func TestLeftBranchBlockRefusedWhileAdoptionPending(t *testing.T) {
	ours := withKeptSuffixChain(t)
	adopted := linkedBlock(t, 6, common.GetHashFromBytes(ours[5]), 1_000_000_000, 0xB)

	require.False(t, IsLeftBranchBlock(6, ours[6]), "no fork rewind yet: nothing is refused")

	require.True(t, RewindForFork(5, ForkAdoption{Required: 11, ForkBlock: adopted.BlockHash.GetBytes(), ForkHeight: 6}))
	require.Equal(t, int64(5), common.GetHeight())

	require.True(t, IsLeftBranchBlock(6, ours[6]), "our removed block 6 must not come back by sync")
	require.False(t, IsLeftBranchBlock(6, adopted.BlockHash.GetBytes()), "the adopted branch's block is welcome")
	require.False(t, IsLeftBranchBlock(6, []byte{0xC3}), "a third branch is not the one we left")
	require.False(t, IsLeftBranchBlock(7, ours[7]), "only the fork height is guarded")

	clearKeptSuffix()
	require.False(t, IsLeftBranchBlock(6, ours[6]), "without a record nothing is refused")
}
