package services

import (
	"bytes"
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/wallet"
	"github.com/stretchr/testify/require"
)

// Stage 2D (design sec. 6, 7): a rewind brings the EVM store back through its
// undo records to a persist point, checked before anything is touched;
// start-up walks from the store's E.

func evmNonceAt(addrByte byte) uint64 {
	var a common.Address
	a.ByteValue[0] = addrByte
	blocks.StateMutex.Lock()
	defer blocks.StateMutex.Unlock()
	return blocks.State.GetNonce(a)
}

func setEVMNonce(addrByte byte, n uint64) {
	var a common.Address
	a.ByteValue[0] = addrByte
	blocks.StateMutex.Lock()
	blocks.State.SetNonce(a, n)
	blocks.State.ResetTransient() // a finished transaction: nothing left to revert
	blocks.StateMutex.Unlock()
}

// storeEVMChain stores blocks 0..top with every native snapshot; heights for
// which persist says so are persist points; nonce of 0xAA = the height of the
// last change in changes.
func storeEVMChain(t *testing.T, top int64, persist func(int64) bool, changes ...int64) {
	t.Helper()
	blocks.InitStateDB()
	account.Accounts = account.AccountsType{AllAccounts: map[[common.AddressLength]byte]account.Account{}}
	for i := 0; i < 256; i++ {
		account.StakingAccounts[i] = account.StakingAccountsType{AllStakingAccounts: map[[common.AddressLength]byte]account.StakingAccount{}}
	}
	account.DexAccounts = account.DexAccountsType{AllDexAccounts: map[[common.AddressLength]byte]account.DexAccount{}}
	for h := int64(0); h <= top; h++ {
		for _, c := range changes {
			if c == h {
				setEVMNonce(0xAA, uint64(h))
			}
		}
		require.NoError(t, account.StoreAccounts(h))
		require.NoError(t, account.StoreStakingAccounts(h))
		require.NoError(t, account.StoreDexAccounts(h))
		storeTestBlock(t, h, 0, 0)
		if persist(h) {
			require.NoError(t, blocks.PersistEVMState(h))
		}
	}
}

func scStored(t *testing.T, h int64) bool {
	t.Helper()
	_, found, err := database.MainDB.GetOptional(append(common.StateCommitDBPrefix[:], common.GetByteInt64(h)...))
	require.NoError(t, err)
	return found
}

// A rewind to a persist point between two others: the EVM state of that
// point, E moved to it, the SC markers above deleted.
func TestRewindToAPersistPointBetweenTwoOthers(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	withTempDB(t)
	storeEVMChain(t, 10, func(int64) bool { return true }, 3, 7)
	savedHeight := common.GetHeight()
	defer common.SetHeight(savedHeight)
	common.SetHeight(10)

	ResetAccountsAndBlocksSync(5)

	require.Equal(t, int64(5), common.GetHeight())
	require.Equal(t, uint64(3), evmNonceAt(0xAA), "the EVM state of height 5")
	blocks.StateMutex.Lock()
	e := blocks.State.Height()
	blocks.StateMutex.Unlock()
	require.Equal(t, int64(5), e)
	require.True(t, scStored(t, 5))
	for h := int64(6); h <= 10; h++ {
		require.False(t, scStored(t, h), "SC+%d survived the rewind", h)
	}
	require.NoError(t, blocks.VerifyStateCommit(5))
}

// A height without SC is no rewind target: the check refuses it and the
// rewind lands on the persist point below.
func TestRewindRefusedOnAHeightWithoutSC(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	withTempDB(t)
	storeEVMChain(t, 10, func(h int64) bool { return h%2 == 0 }, 3, 7)
	savedHeight := common.GetHeight()
	defer common.SetHeight(savedHeight)
	common.SetHeight(10)

	require.Error(t, blocks.CanRewindEVMState(5))
	ResetAccountsAndBlocksSync(5)
	require.Equal(t, int64(4), common.GetHeight())
	require.Equal(t, uint64(3), evmNonceAt(0xAA))
}

// Design sec. 7: blocks and native snapshots above E without SC (a crash
// before the persist batch) - start-up accepts E and removes the rest.
func TestStartUpWalksFromE(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	withTempDB(t)
	storeLinkedChain(t, 8, func(h int64) bool { return h <= 5 })
	savedHeight := common.GetHeight()
	defer common.SetHeight(savedHeight)
	common.SetHeight(8)
	// checkMainChain ends by selecting the wallet of the tip's schemes; an
	// active wallet without a file answers "no wallet" instead of a nil
	// dereference.
	savedWallet := wallet.GetActiveWallet()
	empty := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	wallet.SetActiveWallet(&empty)
	t.Cleanup(func() { wallet.SetActiveWallet(savedWallet) })

	h, err := checkMainChain()
	require.NoError(t, err)
	require.Equal(t, int64(5), h)
	for above := int64(6); above <= 8; above++ {
		_, err := blocks.LoadBlock(above)
		require.Error(t, err, "block %d above E survived the start-up", above)
		require.False(t, account.AccountsStoredAtHeight(above))
	}
}

// Ruling 2: a native snapshot the target needs that cannot be loaded refuses
// the rewind before anything is touched; nothing is fatal.
func TestRewindRefusedWhenANativeSnapshotIsUnreadable(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	savedFatal := blocks.EVMStateFatal
	fatal := 0
	blocks.EVMStateFatal = func(string) { fatal++ }
	t.Cleanup(func() { blocks.EVMStateFatal = savedFatal })
	savedHeight, savedSyncing := common.GetHeight(), common.IsSyncing.Load()
	t.Cleanup(func() {
		common.SetHeight(savedHeight)
		common.IsSyncing.Store(savedSyncing)
	})

	snapshotKeys := func() map[string]string {
		out := map[string]string{}
		for _, p := range [][2]byte{common.EVMSlotDBPrefix, common.EVMRecordDBPrefix, common.EVMCodeDBPrefix,
			common.EVMStorageNodeDBPrefix, common.EVMContractNodeDBPrefix, common.EVMTokenIndexDBPrefix,
			common.EVMUndoDBPrefix, common.EVMMetaDBPrefix, common.StateCommitDBPrefix, common.BlockByHeightDBPrefix} {
			keys, err := database.MainDB.LoadAllKeys(p[:])
			require.NoError(t, err)
			for _, k := range keys {
				v, err := database.MainDB.Get(k)
				require.NoError(t, err)
				out[string(k)] = string(v)
			}
		}
		return out
	}
	for _, corrupt := range []struct {
		name string
		do   func(t *testing.T)
	}{
		{"the DEX snapshot deleted", func(t *testing.T) {
			// No DEX snapshot at or below 4: every one from 0 to 4 gone.
			for h := int64(0); h <= 4; h++ {
				require.NoError(t, database.MainDB.Delete(append(common.DexAccountsDBPrefix[:], common.GetByteInt64(h)...)))
			}
		}},
		{"the staking snapshot corrupted", func(t *testing.T) {
			// At every candidate from 0 to 4 (fix round 1, M3: a single
			// unloadable candidate is skipped for the next one below).
			for h := int64(0); h <= 4; h++ {
				key := append(append(common.StakingAccountsDBPrefix[:], common.GetByteInt64(h)...), 7)
				require.NoError(t, database.MainDB.Put(key, []byte{0xff, 0xff, 0xff}))
			}
		}},
	} {
		t.Run(corrupt.name, func(t *testing.T) {
			withTempDB(t)
			storeEVMChain(t, 10, func(int64) bool { return true }, 3, 7)
			common.SetHeight(10)
			common.IsSyncing.Store(false)
			corrupt.do(t)
			// The rewind is asked for 4 and no candidate at or below it
			// loads.
			accs, dex := account.Accounts.Marshal(), account.DexAccounts.AllDexAccounts
			staking := account.StakingAccounts[1].AllStakingAccounts
			keys := snapshotKeys()
			nonce := evmNonceAt(0xAA)

			blocks.StateMutex.Lock()
			eBefore := blocks.State.Height()
			blocks.StateMutex.Unlock()
			resetAccountsAndBlocksSyncLocked(4, nil)

			require.Equal(t, 0, fatal, "EVMStateFatal was called")
			require.Equal(t, int64(10), common.GetHeight())
			require.True(t, common.IsSyncing.Load(), "the refusal report sets sync mode")
			require.True(t, bytes.Equal(accs, account.Accounts.Marshal()), "accounts in memory changed")
			require.Equal(t, len(dex), len(account.DexAccounts.AllDexAccounts))
			require.Equal(t, len(staking), len(account.StakingAccounts[1].AllStakingAccounts))
			require.Equal(t, nonce, evmNonceAt(0xAA))
			blocks.StateMutex.Lock()
			require.Equal(t, eBefore, blocks.State.Height())
			blocks.StateMutex.Unlock()
			require.Equal(t, keys, snapshotKeys(), "an E*/SC key or a stored block changed")
		})
	}
}

// Fix round 1, M2/M3: a candidate whose DEX snapshot is not at exactly its
// height, or whose staking snapshot is corrupt, is skipped: the rewind lands
// on the next persist point below, never loads a lower DEX snapshot.
func TestRewindSkipsACandidateWhoseSnapshotsDoNotLoad(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	savedHeight := common.GetHeight()
	defer common.SetHeight(savedHeight)
	for _, c := range []struct {
		name    string
		corrupt func(t *testing.T)
	}{
		{"no DEX snapshot at the target", func(t *testing.T) {
			require.NoError(t, database.MainDB.Delete(append(common.DexAccountsDBPrefix[:], common.GetByteInt64(5)...)))
		}},
		{"a corrupt staking shard at the target", func(t *testing.T) {
			key := append(append(common.StakingAccountsDBPrefix[:], common.GetByteInt64(5)...), 7)
			require.NoError(t, database.MainDB.Put(key, []byte{0xff, 0xff, 0xff}))
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			withTempDB(t)
			storeEVMChain(t, 10, func(int64) bool { return true }, 3, 7)
			common.SetHeight(10)
			c.corrupt(t)
			require.Error(t, account.CheckSnapshotsLoadable(5))
			ResetAccountsAndBlocksSync(5)
			require.Equal(t, int64(4), common.GetHeight())
			require.NoError(t, blocks.VerifyStateCommit(4))
		})
	}
}

// Fix round 1, M1: a stop between storing block 0 and the genesis persist
// (here the persist batch fails) leaves no SC+0; start-up refuses to run on
// it instead of starting at 0 without a committed state.
func TestStartUpRefusesAnUncommittedGenesis(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	withTempDB(t)
	savedFatal := blocks.EVMStateFatal
	fatal := 0
	blocks.EVMStateFatal = func(string) { fatal++ }
	t.Cleanup(func() { blocks.EVMStateFatal = savedFatal })

	hookRan := false
	restore := database.SetBatchFaultForTest(func(tag string) database.BatchFault {
		if tag == stateDB.PersistBatchTag {
			hookRan = true
			return database.BatchFaultBeforeWrite
		}
		return database.BatchFaultNone
	})
	t.Cleanup(restore)
	storeEVMChain(t, 0, func(int64) bool { return false })
	blocks.PersistEVMStateOrDie(0)
	restore()
	require.True(t, hookRan, "the genesis persist wrote no tagged batch")
	require.Equal(t, 1, fatal)

	blocks.InitStateDB() // the restart
	h, err := checkMainChain()
	require.Error(t, err, "start-up accepted a genesis without SC+0")
	require.Equal(t, int64(0), h, "the error is reported with the stored chain, so the operator is asked")

	// With the persist done, start-up accepts it.
	withTempDB(t)
	storeEVMChain(t, 0, func(int64) bool { return true })
	h, err = checkMainChain()
	require.NoError(t, err)
	require.Equal(t, int64(0), h)
}

// Fix round 2, B: a failed read of the chain height is returned as such,
// before the genesis check - never "the genesis state was not committed",
// which offers to delete a healthy database.
func TestStartUpReportsAnUnreadableChainHeight(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	withTempDB(t)
	storeEVMChain(t, 10, func(int64) bool { return true })
	saved := lastStoredHeight
	lastStoredHeight = func() (int64, error) { return 0, errors.New("injected read failure") }
	t.Cleanup(func() { lastStoredHeight = saved })

	_, err := checkMainChain()
	require.Error(t, err)
	require.True(t, errors.Is(err, errChainHeightUnreadable), "error %v", err)
	require.NotContains(t, err.Error(), "delete")
}
