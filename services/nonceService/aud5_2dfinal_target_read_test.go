package nonceServices

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Stage 2D final review m-1: the rewind-target selection after a failed live
// block reads SC+E. A read that FAILS (not a missing marker: a local storage
// fault) says nothing about E; the selection stops there instead of
// rewinding deeper and dropping block E for a local fault.
func TestTargetReadFaultDoesNotDropTheTip(t *testing.T) {
	logger.InitLogger()
	db := &database.BlockchainDB{}
	pdb, err := db.InitPermanent(filepath.Join(t.TempDir(), "blockchain"))
	if err != nil {
		t.Skipf("RocksDB unavailable: %v", err)
	}
	savedDB, savedHeight, savedSyncing := database.MainDB, common.GetHeight(), common.IsSyncing.Load()
	database.MainDB = pdb
	t.Cleanup(func() {
		pdb.Close()
		database.MainDB = savedDB
		common.SetHeight(savedHeight)
		common.IsSyncing.Store(savedSyncing)
		blocks.InitStateDB()
	})
	blocks.InitStateDB()
	holder := [common.AddressLength]byte{1, 2, 3}
	account.Accounts = account.AccountsType{AllAccounts: map[[common.AddressLength]byte]account.Account{
		holder: {Address: holder, Balance: 1_000_000_000},
	}}
	for i := 0; i < 256; i++ {
		account.StakingAccounts[i] = account.StakingAccountsType{AllStakingAccounts: map[[common.AddressLength]byte]account.StakingAccount{}}
	}
	account.DexAccounts = account.DexAccountsType{AllDexAccounts: map[[common.AddressLength]byte]account.DexAccount{}}
	prev := common.Hash{}
	var parent blocks.Block
	for h := int64(0); h <= 5; h++ {
		parent = lfBlock(t, h, prev)
		if err := parent.StoreBlock(); err != nil {
			t.Fatal(err)
		}
		for _, store := range []func(int64) error{account.StoreAccounts, account.StoreStakingAccounts, account.StoreDexAccounts, blocks.PersistEVMState} {
			if err := store(h); err != nil {
				t.Fatal(err)
			}
		}
		prev = parent.BlockHash
	}
	common.SetHeight(5)
	common.IsSyncing.Store(false)
	newBlock := lfBlock(t, 6, parent.BlockHash)

	saved := liveBlockFunds
	liveBlockFunds = func(*blocks.Block, blocks.Block, *transactionsPool.MerkleTree, bool) error {
		// Fails before any state change (AUD5-3A-4): the refused reset
		// leaves the node on intact state and does not stop it.
		return fmt.Errorf("%w: injected block failure", blocks.ErrNothingApplied)
	}
	t.Cleanup(func() { liveBlockFunds = saved })
	var failed atomic.Int32
	t.Cleanup(blocks.FailStateCommitReadForTest(func(h int64) error {
		if h == 5 && failed.CompareAndSwap(0, 1) {
			return errors.New("injected read failure of SC+5")
		}
		return nil
	}))

	if applyLiveBlock(&newBlock, parent, nil, 5) {
		t.Fatal("the failing block was applied")
	}
	if failed.Load() != 1 {
		t.Fatal("the read of SC+5 never reached the fault")
	}
	if _, err := blocks.LoadBlock(5); err != nil {
		t.Fatalf("block 5 was dropped for a local read fault: %v", err)
	}
	if !account.AccountsStoredAtHeight(5) {
		t.Fatal("the accounts snapshot of 5 was removed")
	}
	if h := common.GetHeight(); h != 5 {
		t.Fatalf("height %d, want 5", h)
	}
	blocks.StateMutex.Lock()
	e := blocks.State.Height()
	blocks.StateMutex.Unlock()
	if e != 5 {
		t.Fatalf("E = %d, want 5", e)
	}
	if !common.IsSyncing.Load() {
		t.Fatal("the refused reset does not report sync mode")
	}
	if err := blocks.VerifyStateCommit(5); err != nil {
		t.Fatal(err)
	}
}
