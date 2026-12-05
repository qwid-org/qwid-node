package services

import (
	"bytes"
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
	hashes := make([][]byte, 0, top+1)
	prev := common.EmptyHash()
	for h := int64(0); h <= top; h++ {
		require.NoError(t, account.StoreAccounts(h))
		require.NoError(t, account.StoreStakingAccounts(h))
		bl := linkedBlock(t, h, prev, supply, tag)
		require.NoError(t, bl.StoreBlock())
		hashes = append(hashes, bl.BlockHash.GetBytes())
		prev = bl.BlockHash
	}
	return hashes
}

func linkedBlock(t *testing.T, h int64, prev common.Hash, supply int64, tag byte) blocks.Block {
	t.Helper()
	sig, err := common.GetSignatureFromBytes(make([]byte, common.SignatureLength(false)), common.EmptyAddress())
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
