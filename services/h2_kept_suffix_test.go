package services

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/stretchr/testify/require"
)

// Audit 2026-12-04 H2 (d): a fork rewind keeps the blocks it removes, and if
// the adopted branch does not pass the old height within ForkAdoptionWindow
// they are re-applied on the fork point - a failed adoption gives the node its
// old chain back instead of leaving it short.

// storeKeptTestChain stores linked blocks 0..top with consistent accounts and
// staking snapshots at every height, and returns their hashes.
func storeKeptTestChain(t *testing.T, top int64, tag byte) [][]byte {
	t.Helper()
	for i := 0; i < 256; i++ {
		account.StakingAccounts[i] = account.StakingAccountsType{
			AllStakingAccounts: map[[common.AddressLength]byte]account.StakingAccount{},
		}
	}
	const supply = int64(1_000_000_000)
	holder := [common.AddressLength]byte{1, 2, 3}
	account.Accounts = account.AccountsType{AllAccounts: map[[common.AddressLength]byte]account.Account{
		holder: {Address: holder, Balance: supply},
	}}
	account.DexAccounts = account.DexAccountsType{AllDexAccounts: map[[common.AddressLength]byte]account.DexAccount{}}
	hashes := make([][]byte, 0, top+1)
	prev := common.EmptyHash()
	for h := int64(0); h <= top; h++ {
		require.NoError(t, account.StoreAccounts(h))
		require.NoError(t, account.StoreStakingAccounts(h))
		// Stage 2D: every height a persist point.
		require.NoError(t, account.StoreDexAccounts(h))
		require.NoError(t, blocks.PersistEVMState(h))
		bl := linkedBlock(t, h, prev, supply, tag)
		require.NoError(t, bl.StoreBlock())
		hashes = append(hashes, bl.BlockHash.GetBytes())
		prev = bl.BlockHash
	}
	return hashes
}

func linkedBlock(t *testing.T, h int64, prev common.Hash, supply int64, tag byte) blocks.Block {
	t.Helper()
	sig, err := common.GetSignatureFromBytes(make([]byte, common.SignatureLength()), common.EmptyAddress())
	require.NoError(t, err)
	bl := blocks.Block{
		BaseBlock: blocks.BaseBlock{
			BaseHeader: blocks.BaseHeader{
				PreviousHash:     prev,
				DelegatedAccount: common.EmptyAddress(),
				OperatorAccount:  common.EmptyAddress(),
				Height:           h,
				Encryption1:      []byte{},
				Encryption2:      []byte{},
				SignatureMessage: []byte{tag},
				Signature:        sig,
			},
			Supply:          supply,
			PriceOracleData: []byte{},
			RandOracleData:  []byte{},
		},
		TransactionsHashes: []common.Hash{},
	}
	hash, err := bl.CalcBlockHash()
	require.NoError(t, err)
	bl.BlockHash = hash
	return bl
}

// withKeptSuffixChain prepares our chain 0..10 at height 10. Kept blocks are
// re-applied by storing them: the synthetic chain carries no transactions or
// signatures to validate, and what is under test is the keeping, not block
// application, which is the sync path's own.
func withKeptSuffixChain(t *testing.T) [][]byte {
	t.Helper()
	logger.InitLogger()
	withTempDB(t)
	blocks.InitStateDB()
	hashes := storeKeptTestChain(t, 10, 0xA)
	saved := applyKeptBlock
	applyKeptBlock = func(bl *blocks.Block, parent blocks.Block) error { return bl.StoreBlock() }
	savedHeight := common.GetHeight()
	t.Cleanup(func() {
		applyKeptBlock = saved
		common.SetHeight(savedHeight)
	})
	common.SetHeight(10)
	return hashes
}

func assertOurChain(t *testing.T, hashes [][]byte) {
	t.Helper()
	top := int64(len(hashes) - 1)
	require.Equal(t, top, common.GetHeight(), "height")
	for h := int64(0); h <= top; h++ {
		got, err := blocks.LoadHashOfBlock(h)
		require.NoError(t, err, "block %d", h)
		require.True(t, bytes.Equal(got, hashes[h]), "block %d is not ours", h)
	}
}

var adoptedFork = []byte{0xF0, 0x0D}

func TestH2FailedAdoptionRestoresTheOldSuffix(t *testing.T) {
	ours := withKeptSuffixChain(t)

	RewindForFork(5, ForkAdoption{Required: 11, ForkBlock: adoptedFork})
	require.Equal(t, int64(5), common.GetHeight())
	_, err := blocks.LoadBlock(6)
	require.Error(t, err, "the fork rewind removes our blocks above the fork point")
	require.True(t, HasKeptSuffix())

	// The adopted branch gets as far as 7, then stops arriving.
	prev, _ := blocks.LoadBlock(5)
	for h := int64(6); h <= 7; h++ {
		bl := linkedBlock(t, h, prev.BlockHash, prev.GetBlockSupply(), 0xB)
		require.NoError(t, bl.StoreBlock())
		common.SetHeight(h)
		prev = bl
	}

	now := time.Now()
	require.False(t, RestoreKeptSuffixIfDue(now), "nothing is re-applied within the window")
	require.Equal(t, int64(7), common.GetHeight())

	require.True(t, RestoreKeptSuffixIfDue(now.Add(ForkAdoptionWindow+time.Minute)))
	assertOurChain(t, ours)
	require.False(t, HasKeptSuffix(), "the record is cleared once the blocks are back")
	var fork common.Hash
	copy(fork[:], adoptedFork)
	require.True(t, IsAbandonedFork(fork.GetBytes()), "the branch given up on is refused from now on")
}

func TestH2KeptSuffixIsDroppedOnceTheBranchPassesTheOldHeight(t *testing.T) {
	withKeptSuffixChain(t)

	RewindForFork(5, ForkAdoption{Required: 11, ForkBlock: adoptedFork})
	common.SetHeight(11) // the adopted branch has passed our old tip

	require.False(t, RestoreKeptSuffixIfDue(time.Now().Add(ForkAdoptionWindow+time.Minute)))
	require.False(t, HasKeptSuffix())
	require.Equal(t, int64(11), common.GetHeight())
}

// A rewind below the kept record's fork point - another fork, the startup
// check - extends the record, so the old chain still comes back whole.
func TestH2DeeperRewindExtendsTheKeptSuffix(t *testing.T) {
	ours := withKeptSuffixChain(t)

	RewindForFork(5, ForkAdoption{Required: 11, ForkBlock: adoptedFork})
	ResetAccountsAndBlocksSync(3)
	require.Equal(t, int64(3), common.GetHeight())

	require.True(t, RestoreKeptSuffixIfDue(time.Now().Add(ForkAdoptionWindow+time.Minute)))
	assertOurChain(t, ours)
}

// A plain rewind keeps nothing: only a fork rewind starts a record.
func TestH2PlainRewindKeepsNothing(t *testing.T) {
	withKeptSuffixChain(t)

	ResetAccountsAndBlocksSync(5)

	require.False(t, HasKeptSuffix())
}

// adoptBranchBlocks stores blocks of the adopted branch on top of our tip up
// to height top, as sync would, and returns the first one's hash.
func adoptBranchBlocks(t *testing.T, top int64) []byte {
	t.Helper()
	prev, err := blocks.LoadBlock(common.GetHeight())
	require.NoError(t, err)
	var first []byte
	for h := common.GetHeight() + 1; h <= top; h++ {
		bl := linkedBlock(t, h, prev.BlockHash, prev.GetBlockSupply(), 0xB)
		require.NoError(t, bl.StoreBlock())
		common.SetHeight(h)
		if first == nil {
			first = bl.BlockHash.GetBytes()
		}
		prev = bl
	}
	return first
}

// The window counts from the adopted branch's last progress, not from the
// rewind: a branch that keeps arriving is never cut off, however long it
// takes, and is not refused when it finally stalls.
func TestH2AdoptionThatKeepsProgressingIsNotRestored(t *testing.T) {
	ours := withKeptSuffixChain(t)
	b6 := linkedBlock(t, 6, common.GetHashFromBytes(ours[5]), 1_000_000_000, 0xB)

	RewindForFork(5, ForkAdoption{Required: 11, ForkBlock: b6.BlockHash.GetBytes(), ForkHeight: 6})
	t0 := time.Now()
	step := ForkAdoptionWindow - time.Minute
	for i, top := range []int64{6, 7, 8} {
		adoptBranchBlocks(t, top)
		now := t0.Add(time.Duration(i+1) * step)
		require.False(t, RestoreKeptSuffixIfDue(now), "a branch still advancing is not restored")
		require.Equal(t, top, common.GetHeight())
	}
	// 3 x 4 min after the rewind - well past one window - still adopted.
	require.True(t, HasKeptSuffix())

	// Then it stalls for a whole window: our chain comes back, but the
	// branch, which was being delivered, is not refused.
	require.True(t, RestoreKeptSuffixIfDue(t0.Add(3*step+ForkAdoptionWindow+time.Second)))
	assertOurChain(t, ours)
	require.False(t, IsAbandonedFork(b6.BlockHash.GetBytes()))
}

// A branch that delivers nothing is restored one window after the rewind, and
// refused (TestH2FailedAdoptionRestoresTheOldSuffix covers the refusal).
func TestH2StalledAdoptionIsRestored(t *testing.T) {
	ours := withKeptSuffixChain(t)

	RewindForFork(5, ForkAdoption{Required: 11, ForkBlock: adoptedFork, ForkHeight: 6})
	t0 := time.Now()
	require.False(t, RestoreKeptSuffixIfDue(t0.Add(ForkAdoptionWindow-time.Minute)))
	require.True(t, RestoreKeptSuffixIfDue(t0.Add(ForkAdoptionWindow+time.Second)))
	assertOurChain(t, ours)
}

// After a restart the window starts again: a node that was down cannot tell
// whether the branch stalled.
func TestH2RestartReArmsTheAdoptionWindow(t *testing.T) {
	ours := withKeptSuffixChain(t)

	RewindForFork(5, ForkAdoption{Required: 11, ForkBlock: adoptedFork, ForkHeight: 6})
	keptArmed.Store(false) // the process restarts; the record is on disk
	t1 := time.Now().Add(time.Hour)

	require.False(t, RestoreKeptSuffixIfDue(t1), "the first look after a start re-arms the window")
	require.False(t, RestoreKeptSuffixIfDue(t1.Add(ForkAdoptionWindow-time.Minute)))
	require.True(t, RestoreKeptSuffixIfDue(t1.Add(ForkAdoptionWindow+time.Second)))
	assertOurChain(t, ours)
}

// Minor 5: a second fork rewind re-targets the record at the new branch, and
// a deeper one also extends it; the height to pass stays our old tip's.
func TestH2SecondForkRewindRetargetsTheKeptSuffix(t *testing.T) {
	withKeptSuffixChain(t)

	RewindForFork(5, ForkAdoption{Required: 11, ForkBlock: adoptedFork, ForkHeight: 6})
	second := []byte{0xBE, 0xEF}
	RewindForFork(3, ForkAdoption{Required: 6, ForkBlock: second, ForkHeight: 4})

	m, ok := loadKeptMeta()
	require.True(t, ok)
	require.Equal(t, int64(3), m.ForkParent)
	require.Equal(t, int64(11), m.Required, "the height to pass is still our old tip's")
	require.Equal(t, int64(4), m.ForkHeight)
	require.True(t, bytes.Equal(fixedHash(second), m.ForkBlock))
}

// Task 5 fix round 1, I4: a local storage fault while re-applying the kept
// blocks is not theirs - the record (the only local copy of them) survives
// and the next settle attempt re-applies the suffix.
func TestH2LocalFaultKeepsTheKeptSuffix(t *testing.T) {
	ours := withKeptSuffixChain(t)
	RewindForFork(5, ForkAdoption{Required: 11, ForkBlock: adoptedFork, ForkHeight: 6})

	store := applyKeptBlock
	faults := 0
	applyKeptBlock = func(bl *blocks.Block, parent blocks.Block) error {
		if bl.GetHeader().Height == 8 && faults == 0 {
			faults++
			return fmt.Errorf("%w: injected", blocks.ErrLocalStorage)
		}
		return store(bl, parent)
	}
	attempts := 0
	wrapped := applyKeptBlock
	applyKeptBlock = func(bl *blocks.Block, parent blocks.Block) error {
		if bl.GetHeader().Height == 6 {
			attempts++
		}
		return wrapped(bl, parent)
	}
	t.Cleanup(func() { applyKeptBlock = store })
	abandoned := func() bool { return IsAbandonedFork(adoptedFork) }
	t0 := time.Now()
	RestoreKeptSuffixIfDue(t0.Add(ForkAdoptionWindow + time.Second))
	require.Equal(t, 1, faults, "the fault was not injected")
	require.True(t, HasKeptSuffix(), "a local fault dropped the kept blocks")
	require.Equal(t, 1, attempts)
	require.True(t, abandoned(), "the first attempt judges a branch that never advanced")

	// Fix round 2, A: the retry waits one window from the fault.
	tFault := t0.Add(ForkAdoptionWindow + time.Second)
	require.False(t, RestoreKeptSuffixIfDue(tFault.Add(time.Second)))
	require.False(t, RestoreKeptSuffixIfDue(tFault.Add(ForkAdoptionWindow-time.Second)))
	require.Equal(t, 1, attempts, "the retry did not wait a window after the local fault")

	// The retry does not judge the branch again: forget the first
	// judgement, and the retry leaves it forgotten.
	forgetAbandonedFork(adoptedFork)
	require.True(t, RestoreKeptSuffixIfDue(tFault.Add(ForkAdoptionWindow+time.Second)), "the retry did not re-apply")
	require.Equal(t, 2, attempts)
	require.False(t, abandoned(), "the local-fault retry refreshed the abandoned-fork mark")
	assertOurChain(t, ours)
	require.False(t, HasKeptSuffix())
}

func forgetAbandonedFork(hash []byte) {
	var k [common.HashLength]byte
	copy(k[:], hash)
	abandonedForksMutex.Lock()
	delete(abandonedForks, k)
	abandonedForksMutex.Unlock()
}
