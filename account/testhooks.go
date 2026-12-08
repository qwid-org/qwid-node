package account

// Test fixtures use the native record API and can bind an isolated memory store.

import (
	"fmt"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"maps"
	"strings"
)

// UseMemStoreForTest binds an empty memory store and publishes its mirrors.
func UseMemStoreForTest() {
	BindStore(&memoryKV{rows: familyRecords{}})
	ReloadMirrors()
}

// ResetStateForTest empties the bound test store and resets its mirrors.
func ResetStateForTest() {
	defer TakeWriterForTest()()

	if kv := usableTestStore(); kv != nil {
		restoreTestRows(kv, nil)
		BindStore(kv)
		ReloadMirrors()
		return
	}
	UseMemStoreForTest()
}

// ResetStakingForTest clears staking, including pending operator triggers.
func ResetStakingForTest() {
	defer TakeWriterForTest()()

	if kv := usableTestStore(); kv != nil {
		for _, typ := range []byte{TypeStakingEntry, TypeDelegated, TypeOperatorCandidateIndex, TypeYoungLockIndex, TypePacingExpiryIndex} {
			removeTestRows(kv, typ)
		}
		accountsRWMutex.Lock()
		totals := nativeAccounts.supplyTotals()
		totals.Staked, totals.Rewards = 0, 0
		nativeAccounts.put(TypeSupplyTotals, "", EncodeSupplyTotals(totals))
		accountsRWMutex.Unlock()
		ReloadMirrors()
		return
	}
	UseMemStoreForTest()
}

// SnapshotStateForTest copies the whole native state and returns the function
// that puts the copy back (a test that must leave the state as it found it).
func SnapshotStateForTest() (restore func()) {
	kv := usableTestStore()
	if kv == nil {
		UseMemStoreForTest()
		kv = nativeAccounts.kv
	}
	rows := testRecords(kv)
	touched, before := operatorTouched, stakersBefore
	for i := range before {
		before[i].held = maps.Clone(before[i].held)
	}
	return func() {
		restoreTestRows(kv, rows)
		BindStore(kv)
		ReloadMirrors()
		stakingRWMutex.Lock()
		operatorTouched, stakersBefore = touched, before
		stakingRWMutex.Unlock()
	}
}

// SetAccountForTest stores a under a.Address.
func SetAccountForTest(a Account) {
	defer TakeWriterForTest()()

	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	nativeAccounts.setCounters(a.Address, Counters{Sent: a.SentCount, Received: a.ReceivedCount})
	a.SentCount, a.ReceivedCount = 0, 0
	if err := nativeAccounts.store(a); err != nil {
		panic(err)
	}
}

// AccountsSnapshotBytesForTest returns the account records ordered by type and key.
func AccountsSnapshotBytesForTest() []byte {
	accountsRWMutex.RLock()
	defer accountsRWMutex.RUnlock()

	rows := familyRecords{}
	for _, typ := range []byte{TypeAccount, TypeRecoveryBind, TypeHistoryCounters, TypeSupplyTotals, TypeSchemeBreaks} {
		for k, v := range nativeAccounts.records(typ, nil) {
			rows.put(typ, k, v)
		}
	}
	return encodeFamilySnapshot(rows)
}

// SetStakingEntryForTest stores the entry and updates its totals and indexes.
func SetStakingEntryForTest(n int, e StakingEntry) {
	defer TakeWriterForTest()()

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
	defer TakeWriterForTest()()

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
	defer TakeWriterForTest()()

	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	if old, ok := nativeAccounts.bind(key); ok {
		nativeAccounts.bindExpiry.remove(KeyBindExpiry(old.Height, key))
	}
	nativeAccounts.put(TypeRecoveryBind, string(key[:]), EncodeRecoveryBind(b))
	nativeAccounts.bindExpiry.add(KeyBindExpiry(b.Height, key))
}

func SetPoolForTest(token [20]byte, p Pool) {
	defer TakeWriterForTest()()
	SetPool(token, p)
}
func SetSharesForTest(token, provider [20]byte, z int64) {
	defer TakeWriterForTest()()
	SetShares(token, provider, z)
}
func SharesForTest(token, provider [20]byte) int64 { return GetShares(token, provider) }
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
		for key, b := range liveStaking.records(TypeStakingEntry, []byte{byte(n)}) {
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
	n := 0
	for range dexState.records(TypeDexPool, nil) {
		n++
	}
	return n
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
	entries := make([]StakingEntry, 0, 0)
	for key, b := range liveStaking.records(TypeStakingEntry, []byte{byte(n)}) {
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

func BindStoreForTest(kv KV) func() {
	if kv == nil {
		panic("native store missing")
	}
	stakingRWMutex.Lock()
	accountsRWMutex.Lock()
	dexRWMutex.Lock()
	a, s, d := nativeAccounts, liveStaking, dexState
	touched, before := operatorTouched, stakersBefore
	setStoreLocked(kv)
	dexRWMutex.Unlock()
	accountsRWMutex.Unlock()
	stakingRWMutex.Unlock()
	restore := func() {
		stakingRWMutex.Lock()
		accountsRWMutex.Lock()
		dexRWMutex.Lock()
		nativeAccounts, liveStaking, dexState = a, s, d
		operatorTouched, stakersBefore = touched, before
		BumpStakingGeneration()
		dexRWMutex.Unlock()
		accountsRWMutex.Unlock()
		stakingRWMutex.Unlock()
	}
	defer func() {
		if fault := recover(); fault != nil {
			restore()
			panic(fault)
		}
	}()
	ReloadMirrors()
	return restore
}

var testRecordTypes = []byte{TypeAccount, TypeRecoveryBind, TypeDelegated, TypeStakingEntry, TypeDexPool, TypeDexShare, TypeSupplyTotals, TypeSchemeBreaks, TypeHistoryCounters, TypePolicyDueIndex, TypeBindExpiryIndex, TypeYoungLockIndex, TypeOperatorCandidateIndex, TypePacingExpiryIndex}

func usableTestStore() KV {
	kv := nativeAccounts.kv
	if kv == nil {
		return nil
	}
	// A fixture can finish by closing its temporary RocksDB. The following
	// isolated fixture starts with a fresh memory store in that case.
	_, _, err := kv.Scan(TypeAccount, nil, nil, 1)
	if err != nil && (strings.Contains(err.Error(), "database is closed") || strings.Contains(err.Error(), "broken by a failed write")) {
		return nil
	}
	if err != nil {
		raiseStorageFault(err)
	}
	return kv
}

// NativeRecordsForTest returns a deterministic dump of all native records.
func NativeRecordsForTest() []byte {
	return encodeFamilySnapshot(testRecords(nativeAccounts.kv))
}

func testRecords(kv KV) familyRecords {
	rows := familyRecords{}
	for _, typ := range testRecordTypes {
		for k, v := range (recordStore{kv: kv}).records(typ, nil) {
			rows.put(typ, k, v)
		}
	}
	return rows
}
func removeTestRows(kv KV, typ byte) {
	for k := range (recordStore{kv: kv}).records(typ, nil) {
		if err := kv.Delete(typ, []byte(k)); err != nil {
			raiseStorageFault(err)
		}
	}
}
func restoreTestRows(kv KV, rows familyRecords) {
	for _, typ := range testRecordTypes {
		removeTestRows(kv, typ)
	}
	rows.ordered(func(t byte, k string, v []byte) {
		if err := kv.Put(t, []byte(k), v); err != nil {
			raiseStorageFault(err)
		}
	})
}

func StoreViewInputsForTest(height int64) error { return database.MainDB.Put(ViewInputsPut(height)) }

func deleteViewKeys(keys [][]byte) error {
	if len(keys) == 0 {
		return nil
	}
	batch := database.NewBatch()
	for _, k := range keys {
		batch.Delete(k)
	}
	return database.MainDB.CommitBatch(batch)
}

func PruneViewInputsForTest(height int64) error {
	keys, err := ViewInputsPrune(height, 64)
	if err != nil {
		return err
	}
	return deleteViewKeys(keys)
}

func RemoveViewInputsAboveForTest(height int64) error {
	for {
		keys, err := database.MainDB.KeysAfter(common.NativeViewDBPrefix[:], ViewInputsKey(height), 64)
		if err != nil {
			return err
		}
		if err = deleteViewKeys(keys); err != nil {
			return err
		}
		if len(keys) < 64 {
			return nil
		}
	}
}

// WithWriterForTest scopes the fixture writer role to setup between wired operations.
func WithWriterForTest(f func()) { defer TakeWriterForTest()(); f() }
