package nonceServices

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// lfBlock is a minimal stored block at h linked to prev.
func lfBlock(t *testing.T, h int64, prev common.Hash) blocks.Block {
	t.Helper()
	sig, err := common.GetSignatureFromBytes(make([]byte, common.SignatureLength()), common.EmptyAddress())
	if err != nil {
		t.Fatal(err)
	}
	bl := blocks.Block{
		BaseBlock: blocks.BaseBlock{
			BaseHeader: blocks.BaseHeader{PreviousHash: prev, Height: h, Encryption1: []byte{}, Encryption2: []byte{},
				DelegatedAccount: common.EmptyAddress(), OperatorAccount: common.EmptyAddress(),
				SignatureMessage: []byte{1}, Signature: sig},
			Supply: 1_000_000_000, PriceOracleData: []byte{}, RandOracleData: []byte{},
		},
		TransactionsHashes: []common.Hash{},
	}
	if bl.BlockHash, err = bl.CalcBlockHash(); err != nil {
		t.Fatal(err)
	}
	return bl
}

// Stage 2D ruling 1 / fix round 1 I1, the live path: a live block whose
// application hits a local storage fault (blocks.ErrLocalStorage) - here
// after it changed a balance - is not applied and judges nothing: the node is
// at the parent with the parent's state, StateMutex is free, and the same
// block applies once the fault is gone. applyLiveBlock is everything the "bl"
// handler does after CheckBaseBlock, which holds no penalty; that a failed
// store read during application IS ErrLocalStorage is
// blocks.TestStorageErrorFailsTheBlock / TestTokenLookupFaultIsLocal.
func TestTokenLookupFaultIsLocal(t *testing.T) {
	logger.InitLogger()
	db := &database.BlockchainDB{}
	pdb, err := db.InitPermanent(filepath.Join(t.TempDir(), "blockchain"))
	if err != nil {
		t.Skipf("RocksDB unavailable: %v", err)
	}
	savedDB, savedHeight := database.MainDB, common.GetHeight()
	database.MainDB = pdb
	t.Cleanup(func() {
		pdb.Close()
		database.MainDB = savedDB
		common.SetHeight(savedHeight)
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
	newBlock := lfBlock(t, 6, parent.BlockHash)

	faults := 0
	saved := liveBlockFunds
	liveBlockFunds = func(*blocks.Block, blocks.Block, *transactionsPool.MerkleTree, bool) error {
		if faults == 0 {
			faults++
			account.SetBalance(holder, 0)
			return fmt.Errorf("%w: injected token lookup fault", blocks.ErrLocalStorage)
		}
		return nil
	}
	t.Cleanup(func() { liveBlockFunds = saved })

	if applyLiveBlock(&newBlock, parent, nil, 5) {
		t.Fatal("a block whose application hit a local fault was applied")
	}
	if common.GetHeight() != 5 || account.GetBalance(holder) != 1_000_000_000 {
		t.Fatalf("after the fault: height %d balance %d, want the parent's", common.GetHeight(), account.GetBalance(holder))
	}
	if _, err := blocks.LoadBlock(6); err == nil {
		t.Fatal("the failed block was stored")
	}
	if !blocks.StateMutex.TryLock() {
		t.Fatal("StateMutex is held")
	}
	blocks.StateMutex.Unlock()
	if err := blocks.VerifyStateCommit(5); err != nil {
		t.Fatal(err)
	}

	if !applyLiveBlock(&newBlock, parent, nil, 5) {
		t.Fatal("the same block does not apply once the fault is gone")
	}
	if common.GetHeight() != 6 {
		t.Fatalf("height %d, want 6", common.GetHeight())
	}
	if err := blocks.VerifyStateCommit(6); err != nil {
		t.Fatalf("block 6 is not a persist point: %v", err)
	}
}
