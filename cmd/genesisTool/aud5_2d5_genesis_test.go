package main

import (
	"bytes"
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
func TestGenesisPersistsSC0AndNW0(t *testing.T) {
	TestGenesisProcedureEndToEnd(t) // block 0 created by InitGenesis on a temp database

	for _, k := range [][]byte{
		account.ViewInputsKey(0),
		append(common.StateCommitDBPrefix[:], common.GetByteInt64(0)...),
	} {
		if _, found, err := database.MainDB.GetOptional(k); err != nil || !found {
			t.Fatalf("genesis did not store %x (%v)", k[:2], err)
		}
	}
	if err := blocks.VerifyStateCommit(0); err != nil {
		t.Fatal(err)
	}

	stored, err := database.MainDB.Get(account.ViewInputsKey(0))
	if err != nil {
		t.Fatal(err)
	}
	totals, _, err := account.DecodeViewInputs(stored)
	_, expected := account.ViewInputsPut(0)
	if err != nil || totals != account.Totals() || !bytes.Equal(stored, expected) {
		t.Fatalf("genesis view inputs differ from live genesis: totals %+v, error %v", totals, err)
	}
	block, err := blocks.LoadBlock(0)
	if err != nil || totals.Balances+totals.Staked+totals.Rewards+block.BlockFee != block.GetBlockSupply() {
		t.Fatalf("genesis supply differs from view inputs: totals %+v, error %v", totals, err)
	}

	fatal := 0
	saved := blocks.StateFatal
	blocks.StateFatal = func(string) { fatal++ }
	t.Cleanup(func() { blocks.StateFatal = saved })
	savedHeight := common.GetHeight()
	t.Cleanup(func() { common.SetHeight(savedHeight) })
	common.SetHeight(0)
	if err := blocks.CanRewindState(0); err != nil {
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
