package services

import (
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/stretchr/testify/require"
)

// TestStartupRefusesAStateItsStoredBlockDidNotProduce (HOSTSUPPLY-08): the
// block index at P+1 names the competing block b while the state, the undo
// journal and SC+(P+1) are a1's. No kill makes this database; a block index
// written apart from the state (a hand repair, a copied block store) does.
// Start-up must not continue at P+1 on a1's state under b.
func TestStartupRefusesAStateItsStoredBlockDidNotProduce(t *testing.T) {
	f := newSCFork(t)
	require.Empty(t, f.scBindingProblems(t), "setup")
	b := database.NewBatch()
	b.Put(append(common.BlocksDBPrefix[:], f.b.BlockHash.GetBytes()...), f.b.GetBytes())
	b.Put(append(common.BlockByHeightDBPrefix[:], common.GetByteInt64(f.p+1)...), f.b.BlockHash.GetBytes())
	require.NoError(t, database.MainDB.CommitBatch(b))
	require.NotEmpty(t, f.scBindingProblems(t), "the planted index is a mismatch")

	h, err := restartNode(t)
	t.Logf("start-up: height %d, error %v", h, err)
	require.ErrorIs(t, err, blocks.ErrStateCommitMismatch, "start-up must stop on the marker naming another block")
	if err == nil && h >= f.p+1 {
		stored, _ := blocks.LoadHashOfBlock(f.p + 1)
		t.Errorf("start-up continued at %d with block %x stored at %d and the state root %x (b's is %x)",
			h, stored[:8], f.p+1, mustRoot(t), f.rootB)
	}
}

func mustRoot(t *testing.T) []byte {
	t.Helper()
	r, err := blocks.ComputeStateRoot()
	require.NoError(t, err)
	return r.GetBytes()
}
