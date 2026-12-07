package main

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/services"
)

// Stage 2D: genesis is a persist point like any other - it stores its own
// DEX snapshot AT 0 and the EVM persist batch with SC+0, so a rewind to 0
// needs neither the DEX fallback nor cmd/mining's fresh-database writes
// (openNodeState does not make them).
func TestGenesisStoresDexSnapshotAtZero(t *testing.T) {
	TestGenesisProcedureEndToEnd(t) // block 0 created by InitGenesis on a temp database

	for _, k := range [][]byte{
		append(common.DexAccountsDBPrefix[:], common.GetByteInt64(0)...),
		append(common.StateCommitDBPrefix[:], common.GetByteInt64(0)...),
	} {
		if _, found, err := database.MainDB.GetOptional(k); err != nil || !found {
			t.Fatalf("genesis did not store %x (%v)", k[:2], err)
		}
	}
	if err := account.LoadDexAccounts(0); err != nil {
		t.Fatal(err)
	}
	if err := blocks.VerifyStateCommit(0); err != nil {
		t.Fatal(err)
	}

	fatal := 0
	saved := blocks.EVMStateFatal
	blocks.EVMStateFatal = func(string) { fatal++ }
	t.Cleanup(func() { blocks.EVMStateFatal = saved })
	savedHeight := common.GetHeight()
	t.Cleanup(func() { common.SetHeight(savedHeight) })
	common.SetHeight(0)
	if err := blocks.CanRewindEVMState(0); err != nil {
		t.Fatalf("height 0 is no rewind target: %v", err)
	}
	services.ResetAccountsAndBlocksSync(0)
	if fatal != 0 || common.GetHeight() != 0 {
		t.Fatalf("the rewind to 0: fatal %d, height %d", fatal, common.GetHeight())
	}
	if err := blocks.VerifyStateCommit(0); err != nil {
		t.Fatalf("after the rewind to 0: %v", err)
	}
}
