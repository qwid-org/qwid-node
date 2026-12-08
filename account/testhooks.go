package account

// Stage 3F Task 5: test hooks. A NON-test file because tests of other
// packages call it; every exported name ends in ForTest and no production
// file may reference one (TestNoProductionCallsTestHooks). Tests set up and
// read the native state only through these hooks and the read API
// (api_read.go), so the later task that moves the storage changes the
// functions here and never the tests. Today the hooks write the old maps.

import (
	"fmt"
	"maps"
)

// UseMemStoreForTest prepares an empty state for a test binary's TestMain. On
// the maps it is ResetStateForTest; Task 23 makes it bind a memory KV.
func UseMemStoreForTest() { ResetStateForTest() }

// ResetStateForTest empties accounts, binds, staking 0..255 (maps
// initialised), the DEX, the operator triggers and the pending-policy index,
// and bumps the staking generation.
func ResetStateForTest() {
	InitEmptyNativeState()

}

// ResetStakingForTest clears staking, including pending operator triggers.
func ResetStakingForTest() {
	resetStaking()
}

// SnapshotStateForTest copies the whole native state and returns the function
// that puts the copy back (a test that must leave the state as it found it).
func SnapshotStateForTest() (restore func()) {
	accountsRWMutex.RLock()
	acc := familyRecords{}
	nativeAccounts.rows.ordered(func(typ byte, k string, v []byte) { acc.put(typ, k, v) })
	accountsRWMutex.RUnlock()

	stakingRWMutex.RLock()
	stakingDump := encodeFamilySnapshot(liveStaking.rows)
	touched := operatorTouched
	cloneBefore := func(src [256]parentStakers) [256]parentStakers {
		for i := range src {
			src[i].held = maps.Clone(src[i].held)
		}
		return src
	}
	before := cloneBefore(stakersBefore)
	stakingRWMutex.RUnlock()

	dexRWMutex.RLock()
	dexDump := encodeFamilySnapshot(dexState.rows)
	dexRWMutex.RUnlock()

	return func() {
		accountsRWMutex.Lock()
		rows := familyRecords{}
		acc.ordered(func(typ byte, k string, v []byte) { rows.put(typ, k, v) })
		nativeAccounts.install(rows)
		accountsRWMutex.Unlock()
		stakingRWMutex.Lock()
		liveStaking = *decoded(decodeStakingFamily(stakingDump))
		operatorTouched, stakersBefore = touched, cloneBefore(before)
		BumpStakingGeneration()
		stakingRWMutex.Unlock()
		dexRWMutex.Lock()
		dexState = decoded(decodeDexFamily(dexDump))
		dexRWMutex.Unlock()
	}
}

// SetAccountForTest stores a under a.Address.
func SetAccountForTest(a Account) {
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	nativeAccounts.setCounters(a.Address, Counters{Sent: a.SentCount, Received: a.ReceivedCount})
	a.SentCount, a.ReceivedCount = 0, 0
	if err := nativeAccounts.store(a); err != nil {
		panic(err)
	}
}

// AccountsSnapshotBytesForTest returns the complete in-memory snapshot encoding.
// Tests comparing the bytes use a single account so map iteration is deterministic.
func AccountsSnapshotBytesForTest() []byte {
	accountsRWMutex.RLock()
	defer accountsRWMutex.RUnlock()
	return encodeFamilySnapshot(nativeAccounts.rows)
}

// SetStakingEntryForTest stores e in delegated account n under e.Staker. On
// the old struct: Deposits become positive StakingDetails at their heights,
// Locks the five parallel slices; AccPaid must be zero until Task 16.
func SetStakingEntryForTest(n int, e StakingEntry) {
	if n < 1 || n > 255 {
		panic(fmt.Sprintf("SetStakingEntryForTest: delegated account %d out of 1..255", n))
	}

	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	old := liveStaking.entry(n, e.Staker)
	if err := addStakingSupply(e.Stake-old.Stake, e.Rewards-old.Rewards); err != nil {
		panic(err)
	}
	liveStaking.putEntry(n, e)
	if len(old.Deposits)+len(e.Deposits) == 0 {
		d := liveStaking.delegated[n]
		d.Total += e.Stake - old.Stake
		if old.Stake == 0 && e.Stake > 0 {
			d.Stakers++
		}
		if old.Stake > 0 && e.Stake == 0 {
			d.Stakers--
		}
		liveStaking.putDelegated(n, d)
	} else {
		rebuildStakingGroupForTest(n)
	}
	BumpStakingGeneration()
}

// SetDelegatedForTest reads delegated account n, lets f set StakeChangedAt,
// Operator, PendingOperator, PendingSince, RandCommit and RandCommitHeight,
// and writes those six back. Total, Stakers and Schedule are derived: a change
// of them is ignored.
func SetDelegatedForTest(n int, f func(d *Delegated)) {
	if n < 0 || n > 255 {
		panic(fmt.Sprintf("SetDelegatedForTest: delegated account %d out of 0..255", n))
	}
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	d := delegatedLocked(n)
	f(&d)
	if inView(n) {
		old := liveStaking.delegated[n]
		d.Total, d.Stakers, d.Schedule = old.Total, old.Stakers, old.Schedule
		if err := addStakingSupply(0, d.Unsettled-old.Unsettled); err != nil {
			panic(err)
		}
		liveStaking.putDelegated(n, d)
	}
	BumpStakingGeneration()
}

// SetRecoveryBindForTest stores b under key.
func SetRecoveryBindForTest(key [32]byte, b RecoveryBind) {
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	if old, ok := nativeAccounts.bind(key); ok {
		nativeAccounts.bindExpiry.remove(KeyBindExpiry(old.Height, key))
	}
	nativeAccounts.put(TypeRecoveryBind, string(key[:]), EncodeRecoveryBind(b))
	nativeAccounts.bindExpiry.add(KeyBindExpiry(b.Height, key))
}

func SetPoolForTest(token [20]byte, p Pool)              { SetPool(token, p) }
func SetSharesForTest(token, provider [20]byte, z int64) { SetShares(token, provider, z) }
func SharesForTest(token, provider [20]byte) int64       { return GetShares(token, provider) }
func DexWritesForTest() (uint64, uint64) {
	dexRWMutex.RLock()
	defer dexRWMutex.RUnlock()
	return dexState.poolWrites, dexState.shareWrites
}

// AllAccountsForTest is every stored account, sorted by address.
func AllAccountsForTest() []Account {
	return RootAccounts()
}

// AllStakingEntriesForTest is every entry of delegated account n, sorted by
// staker.
func AllStakingEntriesForTest(n int) []StakingEntry {
	return ScanStakers(n, [20]byte{}, int(^uint(0)>>1))
}

// CheckInvariantsForTest: here, the totals walk agrees with the delegated
// aggregates and every entry's five lock slices have one length. Task 26
// replaces the body with the offline checker's invariants.
func CheckInvariantsForTest() error {
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	for n := 1; n < 256; n++ {
		var total int64
		var count uint32
		for key, b := range liveStaking.records(liveStaking.rows, TypeStakingEntry, []byte{byte(n)}) {
			addr := [20]byte([]byte(key[1:]))
			e := decoded(DecodeStakingEntry(addr, b))
			if err := entryRefusal(e); err != nil {
				return err
			}
			total += e.Stake
			if e.Stake > 0 {
				count++
			}
		}
		d := liveStaking.delegated[n]
		if d.Total != total || d.Stakers != count {
			return fmt.Errorf("inconsistent delegated record %d", n)
		}
	}
	return nil
}

// PoolCountForTest is the number of stored DEX pools.
func PoolCountForTest() int {
	dexRWMutex.RLock()
	defer dexRWMutex.RUnlock()
	return len(dexState.rows[TypeDexPool])
}

func EnableAssertsForTest() { assertBalances = true }
func WritesForTest() uint64 {
	accountsRWMutex.RLock()
	defer accountsRWMutex.RUnlock()
	return nativeAccounts.writes
}

func rebuildStakingGroupForTest(n int) {
	d := liveStaking.delegated[n]
	d.Total, d.Stakers, d.Schedule = 0, 0, nil
	var h int64
	entries := make([]StakingEntry, 0, len(liveStaking.stakers[n]))
	for key, b := range liveStaking.records(liveStaking.rows, TypeStakingEntry, []byte{byte(n)}) {
		addr := [20]byte([]byte(key[1:]))
		e := decoded(DecodeStakingEntry(addr, b))
		entries = append(entries, e)
		d.Total += e.Stake
		if e.Stake > 0 {
			d.Stakers++
		}
		h = max(h, e.LastStakeHeight)
		if len(e.Deposits) > 0 {
			h = max(h, e.Deposits[len(e.Deposits)-1].Height)
		}
	}
	for _, e := range entries {
		d.Schedule = decoded(ApplyScheduleDelta(d.Schedule, nil, EntrySteps(e.Stake, CutBelow(e.Deposits, h))))
	}
	liveStaking.putDelegated(n, d)
}

func StakingWritesForTest() (delegated, entries uint64) {
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	return liveStaking.delegatedWrites, liveStaking.entryWrites
}

func UseStoreImplForTest(kv KV) func() { return useStoreImplForTest(kv) }

// NativeMapBytesForTest encodes the transitional reference implementation,
// including its local indexes, to compare it with the native store.
func NativeMapBytesForTest() []byte {
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	accountsRWMutex.RLock()
	defer accountsRWMutex.RUnlock()
	dexRWMutex.RLock()
	defer dexRWMutex.RUnlock()
	rows := familyRecords{}
	for _, group := range []familyRecords{nativeAccounts.rows, liveStaking.rows, dexState.rows} {
		group.ordered(func(t byte, k string, v []byte) { rows.put(t, k, v) })
	}
	for _, idx := range []struct {
		t byte
		q *dueIndex
	}{{TypePolicyDueIndex, &nativeAccounts.policyDue}, {TypeBindExpiryIndex, &nativeAccounts.bindExpiry}} {
		for _, k := range idx.q.keys {
			rows.put(idx.t, k, IndexValue())
		}
	}
	for _, idx := range []struct {
		t byte
		q *orderedIndex
	}{{TypeYoungLockIndex, &liveStaking.young}, {TypeOperatorCandidateIndex, &liveStaking.candidates}, {TypePacingExpiryIndex, &liveStaking.pacing}} {
		idx.q.from("", func(k string) bool { rows.put(idx.t, k, IndexValue()); return true })
	}
	return encodeFamilySnapshot(rows)
}
func NativeStoreBytesForTest(kv KV) []byte {
	rows := familyRecords{}
	store := recordStore{kv: kv}
	for _, typ := range []byte{TypeAccount, TypeRecoveryBind, TypeDelegated, TypeStakingEntry, TypeDexPool, TypeDexShare, TypeSupplyTotals, TypeSchemeBreaks, TypeHistoryCounters, TypePolicyDueIndex, TypeBindExpiryIndex, TypeYoungLockIndex, TypeOperatorCandidateIndex, TypePacingExpiryIndex} {
		for k, v := range store.records(nil, typ, nil) {
			rows.put(typ, k, v)
		}
	}
	return encodeFamilySnapshot(rows)
}
