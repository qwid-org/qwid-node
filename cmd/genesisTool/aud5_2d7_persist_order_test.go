package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/genesis"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/wallet"
)

// TestGenesisPersistsNativeFirst (stage 2D, Task 7 fix round 1, item 1):
// genesis is a persist point - its accounts, staking and DEX snapshots at 0
// are written BEFORE the EVM persist batch with SC+0. The batch fails, the
// fatal stop ends InitGenesis: the snapshots are stored, SC+0 is not (with
// the order reversed the stop would come before any snapshot).
func TestGenesisPersistsNativeFirst(t *testing.T) {
	logger.InitLogger()
	home := t.TempDir()
	t.Setenv("HOME", home)
	const pw0, pw1 = "operator-one-password", "operator-two-password"
	newOperatorWallet(t, 0, pw0)
	newOperatorWallet(t, 1, pw1)
	w0, w1 := loadOperatorWallet(t, 0, pw0), loadOperatorWallet(t, 1, pw1)
	k0, err := keysOf(w0)
	if err != nil {
		t.Fatal(err)
	}
	k1, err := keysOf(w1)
	if err != nil {
		t.Fatal(err)
	}
	bare := common.IdentityAddress(common.Address{ByteValue: [common.AddressLength]byte{1}}, common.Address{ByteValue: [common.AddressLength]byte{2}})
	cfgDir := filepath.Join(home, ".qwid", "genesis", "config")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(cfgDir, "genesis.json")
	raw, err := json.MarshalIndent(procedureConfig(k0, k1, bare), "", "    ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	common.ClearChainTagForTest(t)
	if _, err := signFile(cfgPath, cfgPath, w0); err != nil {
		t.Fatal(err)
	}
	common.ClearChainTagForTest(t)
	openNodeState(t, t.TempDir())
	savedWallet := wallet.GetActiveWallet()
	wallet.SetActiveWallet(w0)
	t.Cleanup(func() { wallet.SetActiveWallet(savedWallet) })

	before := wiredchain.StateDump(t)
	fatal := wiredchain.StopOnFatal(t)
	var ran atomic.Bool
	restore := database.SetBatchFaultForTest(func(tag string) database.BatchFault {
		if tag != stateDB.PersistBatchTag || ran.Load() {
			return database.BatchFaultNone
		}
		ran.Store(true)
		return database.BatchFaultBeforeWrite
	})
	t.Cleanup(restore)
	if !wiredchain.RunUntilFatal(func() { genesis.InitGenesis(true) }) {
		t.Fatal("the failed genesis persist did not stop the node")
	}
	if !ran.Load() || len(*fatal) != 1 {
		t.Fatalf("the genesis persist batch: hook ran %v, fatal %q", ran.Load(), *fatal)
	}
	wiredchain.RequireAtomicPersistFailure(t, before, 0, "genesis")
}
