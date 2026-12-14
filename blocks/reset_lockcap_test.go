package blocks

// R4-STATE-01: a staking position holds at most common.MaxActiveLocks (8)
// unreleased locks, common.MaxForeignLocks (7) of them paid by other
// addresses. One predicate, account.LockCounts.CanAdd, judges the producer
// filter, pool admission and the block check (blockLockCounts.reserve) and
// application (account.StakeLocked/StakeLockedFor); genesis load counts the
// same way (genesis.TestGenesisLocksPerPositionBounded).

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/stretchr/testify/require"
)

// capTx is a transaction of k at h-1 declaring exactly its floor gas at gas
// price 1.
func capTx(t *testing.T, k stageBKey, h int64, td transactionsDefinition.TxData, nonce int64) transactionsDefinition.Transaction {
	t.Helper()
	x := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1, Nonce: nonce},
		TxData:  td,
		Height:  h - 1, GasPrice: 1,
	}
	x.GasUsage = x.MinGasUsage()
	k.sign(t, &x)
	return x
}

// capChain applies real blocks of producer opA (delegated account 1) on top
// of a sealed parent, chaining the RANDAO reveals.
type capChain struct {
	c      *switchChain
	parent Block
	seed   byte
	nonce  int64
}

func (r *capChain) h() int64 { return r.parent.GetHeader().Height + 1 }

func (r *capChain) nextNonce() int64 { r.nonce++; return r.nonce }

// tryNext applies a block of txs on r.parent; on a refusal it discards the
// unpersisted writes (the node's reset to the parent) and returns the error.
func (r *capChain) tryNext(t *testing.T, txs ...transactionsDefinition.Transaction) error {
	t.Helper()
	var reveal []byte
	if r.seed > 0 {
		reveal = seedOf(r.seed)
	}
	bl := realBlock(t, r.c.opA, r.h(), r.parent, reveal, seedOf(r.seed+1), txs...)
	applied, err := applyRealBlock(t, bl, r.parent)
	if err != nil {
		if rerr := RewindState(r.parent.GetHeader().Height); rerr != nil {
			t.Fatalf("discard after refused block: %v", rerr)
		}
		return err
	}
	r.parent = applied
	r.seed++
	common.SetHeight(applied.GetHeader().Height)
	return nil
}

func (r *capChain) next(t *testing.T, txs ...transactionsDefinition.Transaction) {
	t.Helper()
	if err := r.tryNext(t, txs...); err != nil {
		t.Fatalf("block %d: %v", r.h(), err)
	}
}

// Lane r4-state's TestResearchR4StateLockCapThroughBlocks at the new cap,
// with pool admission added, under both rule sets: the lock past the cap is
// refused by the producer filter, pool admission, the block check and
// application alike, the owner's own lock takes the slot foreign locks
// cannot, and a released slot is reusable.
func TestLockCapThroughBlocks(t *testing.T) {
	A, F := int(common.MaxActiveLocks), int(common.MaxForeignLocks)
	if A != F+1 {
		t.Fatalf("the test assumes one own slot: MaxActiveLocks %d, MaxForeignLocks %d", A, F)
	}
	for _, rules := range []string{"", common.ConsensusRulesV2} {
		t.Run("rules="+rules, func(t *testing.T) {
			saved := common.ConsensusRules
			common.ConsensusRules = rules
			t.Cleanup(func() { common.ConsensusRules = saved })
			lockCapThroughBlocks(t, A, F)
		})
	}
}

func lockCapThroughBlocks(t *testing.T, A, F int) {
	c := newSwitchChain(t)
	B := c.x // the position's owner: (1, B)
	s0, s1 := anotherRegisteredKey(t), anotherRegisteredKey(t)
	for _, s := range []stageBKey{s0, s1} {
		setBalance(s.addr, int64(F+4)*(common.MinStakingUser+1_000_000))
	}
	setBalance(B.addr, 5*(common.MinStakingUser+1_000_000))
	c.sealParentAt(t, common.GetCurrentTimeStampInSecond()-3000)
	common.SetHeight(c.parent.GetHeader().Height)
	r := &capChain{c: c, parent: c.parent, nonce: 1000}

	lockOf := func(s stageBKey, locked int64) transactionsDefinition.Transaction {
		return capTx(t, s, r.h(), transactionsDefinition.TxData{
			Recipient: B.addr, Amount: common.MinStakingUser, LockedAmount: locked, ReleasePerBlock: 1,
			DelegatedAccountForLocking: common.GetDelegatedAccountAddress(1),
		}, r.nextNonce())
	}
	const long = int64(1_000_000)
	const short = int64(45) // lock 0: released 45 blocks after it was made
	counts := func(h int64) account.LockCounts { return account.GetStakingEntry(1, B.addr.ByteValue).ActiveLocks(h) }
	capped := func(err error) bool { return err != nil && strings.Contains(err.Error(), "active stake lock limit") }
	admitted := func(what string, tx transactionsDefinition.Transaction) {
		t.Helper()
		if kept := AssembleCandidate([]transactionsDefinition.Transaction{tx}, r.h()); len(kept) != 1 {
			t.Fatalf("%s: the producer filter held it back", what)
		}
		if err := PoolStateRefusal(tx, r.h()); err != nil {
			t.Fatalf("%s: pool admission: %v", what, err)
		}
	}
	refusedEverywhere := func(what string, tx transactionsDefinition.Transaction, apply func() error) {
		t.Helper()
		h := r.h()
		if kept := AssembleCandidate([]transactionsDefinition.Transaction{tx}, h); len(kept) != 0 {
			t.Errorf("%s at %d: the producer filter kept it", what, h)
		}
		if err := PoolStateRefusal(tx, h); !capped(err) {
			t.Errorf("%s at %d: pool admission: %v, want the lock limit", what, h, err)
		}
		if err := r.tryNext(t, tx); !capped(err) {
			t.Errorf("%s at %d: block check/apply: %v, want the lock limit", what, h, err)
		}
		err := func() error { defer account.TakeWriterForTest()(); return apply() }()
		if rerr := RewindState(r.parent.GetHeader().Height); rerr != nil {
			t.Fatal(rerr)
		}
		if !capped(err) {
			t.Errorf("%s at %d: application (account package): %v, want the lock limit", what, h, err)
		}
	}

	// Block 1: F third-party locks from two addresses.
	var txs []transactionsDefinition.Transaction
	for i := 0; i < F; i++ {
		s, l := s0, long
		if i%2 == 1 {
			s = s1
		}
		if i == 0 {
			l = short
		}
		txs = append(txs, lockOf(s, l))
	}
	admitted("foreign lock 1", txs[0])
	if kept := AssembleCandidate(append([]transactionsDefinition.Transaction(nil), txs...), r.h()); len(kept) != F {
		t.Fatalf("producer filter kept %d of %d foreign locks", len(kept), F)
	}
	r.next(t, txs...)
	h1 := r.parent.GetHeader().Height
	if got := counts(h1 + 1); got != (account.LockCounts{Total: F, Foreign: F}) {
		t.Fatalf("after %d foreign locks: %+v", F, got)
	}

	refusedEverywhere("foreign lock past the cap", lockOf(s0, long), func() error {
		return account.StakeLockedFor(B.addr.ByteValue, s0.addr.ByteValue, 1, common.MinStakingUser, long, 1, r.h(), r.h(), 1)
	})
	two := []transactionsDefinition.Transaction{lockOf(s0, long), lockOf(s1, long)}
	if kept := AssembleCandidate(append([]transactionsDefinition.Transaction(nil), two...), r.h()); len(kept) != 0 {
		t.Errorf("filter kept %d of two foreign locks into a position with %d foreign", len(kept), F)
	}

	// The owner's own lock takes the last slot.
	own := capTx(t, B, r.h(), transactionsDefinition.TxData{
		Recipient: B.addr, Amount: common.MinStakingUser, LockedAmount: long, ReleasePerBlock: 1,
		DelegatedAccountForLocking: common.GetDelegatedAccountAddress(1),
	}, r.nextNonce())
	admitted("the owner's lock", own)
	r.next(t, own)
	hOwn := r.parent.GetHeader().Height
	if got := counts(hOwn + 1); got != (account.LockCounts{Total: A, Foreign: F}) {
		t.Fatalf("after the owner's lock: %+v", got)
	}
	// Once the owner's pacing ends, its next lock is refused by the cap alone.
	for r.h() < hOwn+common.MinNumberOfBlocksInStake {
		r.next(t)
	}
	if err := account.StakeChangeRefusal(B.addr.ByteValue, 1, common.MinStakingUser, r.h()); err != nil {
		t.Fatalf("pacing still refuses the owner at %d: %v", r.h(), err)
	}
	ownMore := capTx(t, B, r.h(), transactionsDefinition.TxData{
		Recipient: B.addr, Amount: common.MinStakingUser, LockedAmount: long, ReleasePerBlock: 1,
		DelegatedAccountForLocking: common.GetDelegatedAccountAddress(1),
	}, r.nextNonce())
	refusedEverywhere("own lock past the cap", ownMore, func() error {
		return account.StakeLocked(B.addr.ByteValue, 1, common.MinStakingUser, long, 1, r.h(), r.h(), false, 1)
	})
	refusedEverywhere("foreign lock into a full position", lockOf(s1, long), func() error {
		return account.StakeLockedFor(B.addr.ByteValue, s1.addr.ByteValue, 1, common.MinStakingUser, long, 1, r.h(), r.h(), 1)
	})

	// Slot reuse: lock 0 releases at h1+45.
	for r.h() < h1+short {
		r.next(t)
	}
	if got := counts(r.h()); got.Total != A-1 {
		t.Fatalf("at %d (lock 0's release height) %+v, want %d active", r.h(), got, A-1)
	}
	r.next(t) // the cleanup at the release height removes lock 0
	if n := len(account.GetStakingEntry(1, B.addr.ByteValue).Locks); n != A-1 {
		t.Errorf("after the release block %d locks stored, want %d", n, A-1)
	}
	reuse := lockOf(s0, long)
	admitted("foreign lock into the freed slot", reuse)
	r.next(t, reuse)
	if got := counts(r.h()); got != (account.LockCounts{Total: A, Foreign: F}) {
		t.Fatalf("after the reuse: %+v", got)
	}
}

// What stops an outsider filling a position's foreign slots, and for how
// long: each foreign lock needs Amount >= MinStakingUser (StakingRefusal), so
// filling the 7 slots gives the owner 7 x 1,000 QWD; the slowest schedule
// (L = MaxLockBlocks base units at 1 a block, 0.15768 QWD) keeps a slot for
// MaxLockBlocks blocks (~5 years), not one block more. The owner's own lock
// still fits, and the next foreign lock is admitted once a slot releases.
func TestForeignLockSlotsGriefBound(t *testing.T) {
	defer account.TakeWriterForTest()()
	payer, _ := stakingFixture(t)
	owner := costAddress(41)
	const h int64 = 100
	L := common.MaxLockBlocks
	require.NoError(t, account.LockScheduleRefusal(L, 1))
	require.Error(t, account.LockScheduleRefusal(L+1, 1), "a lock outliving MaxLockBlocks")
	account.SetStakingEntryForTest(1, account.StakingEntry{Staker: owner, Stake: common.MinStakingUser})
	for i := 0; i < int(common.MaxForeignLocks); i++ {
		require.NoError(t, account.StakeLockedFor(owner, payer.addr.ByteValue, 1, common.MinStakingUser, L, 1, h, h, 1))
	}
	foreign := func(at int64) error {
		return account.StakeLockedFor(owner, payer.addr.ByteValue, 1, common.MinStakingUser, L, 1, at, at, 1)
	}
	require.Error(t, foreign(h+1))
	require.Error(t, foreign(h+L-1), "the slowest lock still holds its slot one block before MaxLockBlocks")
	require.NoError(t, account.StakeLocked(owner, 1, common.MinStakingUser, L, 1, h+1, h+1, false, 1), "the owner's own lock")
	require.Equal(t, account.LockCounts{Total: common.MaxActiveLocks, Foreign: common.MaxForeignLocks}, account.GetStakingEntry(1, owner).ActiveLocks(h+1))
	require.NoError(t, foreign(h+L), "a foreign slot frees MaxLockBlocks after the lock")
	t.Logf("filling %d foreign slots: %d base units donated into the owner's stake, %d of them locked; the slots hold for %d blocks",
		common.MaxForeignLocks, int64(common.MaxForeignLocks)*common.MinStakingUser, int64(common.MaxForeignLocks)*L, L)
}

// Lane r4-state's TestResearchR4StateJournalAtCap at the new cap: a block of
// third-party locks, each into a position holding MaxActiveLocks-1 locks
// (one own, the rest foreign, senders that do not compress), journals at
// most 601 B per touched position - fix plan 04's budget, 13 GB per
// retention window over 5,000 touches a block x 4,320 blocks. At 64 locks it
// was ~2,943 B. 200 positions by default, a full block's count under
// QWID_HEAVY_TESTS=1.
func TestJournalPerTouchAtLockCap(t *testing.T) {
	n := 200
	if heavyTests() {
		n = int(common.MaxTransactionsPerBlock)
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
	setBalance(payer.addr, int64(n)*(common.MinStakingUser+gas)+gas)
	planted := int(common.MaxActiveLocks) - 1
	txs := make([]transactionsDefinition.Transaction, n)
	for i := range txs {
		target := costAddress(i)
		target[0] = 0x72
		entry := account.StakingEntry{Staker: target, Stake: common.MinStakingUser + int64(planted)*60480, Locks: make([]account.Lock, planted)}
		for j := range entry.Locks {
			var sender [common.AddressLength]byte
			_, _ = rand.Read(sender[:])
			entry.Locks[j] = account.Lock{Amount: 60480, Release: 1, InitBlock: int64(40 + j), Sender: sender, Slots: 1}
		}
		entry.Locks[0].Sender = target // one own lock: the block's lock takes the last foreign slot
		account.SetStakingEntryForTest(1, entry)
		require.Equal(t, account.LockCounts{Total: planted, Foreign: planted - 1}, account.GetStakingEntry(1, target).ActiveLocks(100))
		txs[i] = thirdPartyLock(t, payer, common.Address{ByteValue: target}, common.MinStakingUser, int64(i+1))
		txs[i].GasUsage = gas
		payer.sign(t, &txs[i])
	}
	require.NoError(t, s.Persist(99, nil, nil))
	hashes := pooled(t, txs...)
	require.NoError(t, s.DropCleanReads())
	selected := AssembleCandidate(txs, 100)
	require.Len(t, selected, n)
	_, _, err = CheckBlockTransfers(childOf(last, hashes...), last, nil, true, NoAttestationSettlement(last))
	require.NoError(t, err)
	applyAll(t, selected...)
	require.NoError(t, s.Persist(100, nil, nil))
	prefix := make([]byte, 10)
	copy(prefix, "EU")
	binary.BigEndian.PutUint64(prefix[2:], 100)
	keys, err := backend.KeysAfter(prefix, nil, 1_000_000)
	require.NoError(t, err)
	raw := 0
	for _, key := range keys {
		if !bytes.HasPrefix(key, prefix) {
			continue
		}
		v, ok, err := backend.GetOptional(key)
		require.NoError(t, err)
		require.True(t, ok)
		raw += len(v)
	}
	first := costAddress(0)
	first[0] = 0x72
	require.Equal(t, account.LockCounts{Total: common.MaxActiveLocks, Foreign: common.MaxForeignLocks}, account.GetStakingEntry(1, first).ActiveLocks(100))
	per := raw / n
	t.Logf("%d positions at the cap touched: journal %d bytes, %d per position; %.1f GB per %d-block window at %d touches a block",
		n, raw, per, float64(per)*float64(common.MaxTransactionsPerBlock)*float64(common.SnapshotRetentionBlocks)/1e9,
		common.SnapshotRetentionBlocks, common.MaxTransactionsPerBlock)
	if per > 601 {
		t.Fatalf("journal %d B per touched position at the cap, budget 601 B (fix plan 04)", per)
	}
}
