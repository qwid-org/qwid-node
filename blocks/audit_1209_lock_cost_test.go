package blocks

import (
	"encoding/binary"
	"os"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/stretchr/testify/require"
)

// Gas-full block of third-party locks. Each destination starts with
// MaxActiveLocks-1 live locks so this measures rewriting records at the lock
// cap and their undo journal.
func TestFullBlockAtLockCap(t *testing.T) {
	if !heavyTests() {
		t.Skip("set QWID_HEAVY_TESTS=1 to measure the full block")
	}
	defer account.TakeWriterForTest()()
	payer, last := stakingFixture(t)
	db, err := new(database.BlockchainDB).InitPermanent(t.TempDir())
	require.NoError(t, err)
	defer db.Close()
	backend := stateDB.NewDBBackend(db)
	s, err := stateDB.OpenStore(backend)
	require.NoError(t, err)
	defer account.BindStoreForTest(s.Native())()
	sample := thirdPartyLock(t, payer, common.Address{ByteValue: costAddress(9999)}, common.MinStakingUser, 1)
	gas := sample.MinGasUsage()
	n := min(int(common.MaxTransactionsPerBlock), int(common.MaxGasUsagePerBlock/gas))
	setBalance(payer.addr, int64(n)*(common.MinStakingUser+gas)+gas)
	txs := make([]transactionsDefinition.Transaction, n)
	for i := range txs {
		target := costAddress(i)
		target[0] = 0x71
		entry := account.StakingEntry{Staker: target, Stake: common.MinStakingUser, Locks: make([]account.Lock, common.MaxActiveLocks-1)}
		for j := range entry.Locks {
			entry.Locks[j] = account.Lock{Amount: 10000, Release: 1, InitBlock: int64(j + 1), Sender: target, Slots: 1}
		}
		account.SetStakingEntryForTest(1, entry)
		txs[i] = thirdPartyLock(t, payer, common.Address{ByteValue: target}, common.MinStakingUser, int64(i+1))
		txs[i].GasUsage = gas
		payer.sign(t, &txs[i])
	}
	require.NoError(t, s.Persist(99, nil, nil))
	hashes := pooled(t, txs...)
	require.NoError(t, s.DropCleanReads())
	start := time.Now()
	selected := AssembleCandidate(txs, 100)
	selection := time.Since(start)
	require.Len(t, selected, n)
	start = time.Now()
	_, _, err = CheckBlockTransfers(childOf(last, hashes...), last, nil, true, NoAttestationSettlement(last))
	require.NoError(t, err)
	validation := time.Since(start)
	start = time.Now()
	applyAll(t, selected...)
	execution := time.Since(start)
	start = time.Now()
	require.NoError(t, s.Persist(100, nil, nil))
	persist := time.Since(start)
	prefix := make([]byte, 10)
	copy(prefix, "EU")
	binary.BigEndian.PutUint64(prefix[2:], 100)
	keys, err := backend.KeysAfter(prefix, nil, 10000)
	require.NoError(t, err)
	var journal int
	for _, key := range keys {
		v, ok, err := backend.GetOptional(key)
		require.NoError(t, err)
		require.True(t, ok)
		journal += len(v)
	}
	require.Positive(t, journal)
	t.Logf("%d transfers, %d declared gas, selection %s validation %s execution %s persistence %s journal %d bytes", n, int64(n)*gas, selection, validation, execution, persist, journal)
}

func TestPositionLockLimits(t *testing.T) {
	defer account.TakeWriterForTest()()
	payer, _ := stakingFixture(t)
	owner := costAddress(31)
	addr := common.Address{ByteValue: owner}
	const height int64 = 100
	entry := account.StakingEntry{Staker: owner, Stake: 10000000}
	for i := 0; i < common.MaxForeignLocks-1; i++ {
		entry.Locks = append(entry.Locks, account.Lock{Sender: payer.addr.ByteValue, Amount: 100, Release: 1, InitBlock: height})
	}
	account.SetStakingEntryForTest(1, entry)
	tx := thirdPartyLock(t, payer, addr, common.MinStakingUser, 1)
	counts := blockLockCounts{}
	require.True(t, counts.reserve(tx, height))
	require.False(t, counts.reserve(tx, height))
	foreign := func(h int64) error {
		return account.StakeLockedFor(owner, payer.addr.ByteValue, 1, 100, 100, 1, h, h, 1)
	}
	require.NoError(t, foreign(height))
	require.Error(t, foreign(height))
	require.NoError(t, account.StakeLocked(owner, 1, 100, 100, 1, height, height, false, 1))
	require.Equal(t, account.LockCounts{Total: common.MaxActiveLocks, Foreign: common.MaxForeignLocks}, account.GetStakingEntry(1, owner).ActiveLocks(height))
	require.Error(t, foreign(height+99))
	require.NoError(t, foreign(height+100))
	require.Len(t, account.GetStakingEntry(1, owner).Locks, 1)
	require.NoError(t, account.Unstake(owner, 1, -1, height+100, height+100))
}

func TestProverLotteryVector(t *testing.T) {
	var parent, block Block
	parent.BaseBlock.BaseHeader.Height = 10000
	for i := range parent.BaseBlock.RandMix {
		parent.BaseBlock.RandMix[i] = 0x42
	}
	block.BaseBlock.BaseHeader.Height = 10001
	block.BaseBlock.BlockTimeStamp = 1730000000
	var best common.Hash
	winner := 0
	for id := 1; id <= 128; id++ {
		block.BaseBlock.BaseHeader.DelegatedAccount = common.GetDelegatedAccountAddress(int16(id))
		ticket := LotteryTicket(block, parent)
		if winner == 0 || lotteryValue(ticket).Cmp(lotteryValue(best)) < 0 {
			winner = id
			best = ticket
		}
	}
	want, err := os.ReadFile("../ethereum/sale/prover-bench/expected.bin")
	require.NoError(t, err)
	require.Equal(t, want, append(binary.BigEndian.AppendUint16(nil, uint16(winner)), best[:]...))
}

func TestLockExpiryRewindAndReplay(t *testing.T) {
	defer account.TakeWriterForTest()()
	withBalanceTestDB(t)
	InitStateDB()
	defer account.BindStoreForTest(State.Native())()
	owner := [common.AddressLength]byte{17}
	lock := account.Lock{Amount: 2, Release: 1, InitBlock: 0, Sender: owner}
	account.SetStakingEntryForTest(1, account.StakingEntry{Staker: owner, Stake: 2, Locks: []account.Lock{lock}})
	indexTestBlock(t, 0)
	require.NoError(t, PersistState(0))
	account.CleanReleasedLocks(1)
	indexTestBlock(t, 1)
	require.NoError(t, PersistState(1))
	before, err := StateRootAt(1)
	require.NoError(t, err)
	totals := account.Totals()
	account.CleanReleasedLocks(2)
	require.Empty(t, account.GetStakingEntry(1, owner).Locks)
	indexTestBlock(t, 2)
	require.NoError(t, PersistState(2))
	after, err := StateRootAt(2)
	require.NoError(t, err)
	require.NotEqual(t, before, after)
	require.NoError(t, RewindState(1))
	root, err := ComputeStateRoot()
	require.NoError(t, err)
	require.Equal(t, before, root)
	require.Equal(t, []account.Lock{lock}, account.GetStakingEntry(1, owner).Locks)
	account.CleanReleasedLocks(2)
	require.NoError(t, PersistState(2))
	root, err = StateRootAt(2)
	require.NoError(t, err)
	require.Equal(t, after, root)
	require.Equal(t, totals, account.Totals())
	require.Empty(t, account.GetStakingEntry(1, owner).Locks)
}
