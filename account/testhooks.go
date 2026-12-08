package account

// Stage 3F Task 5: test hooks. A NON-test file because tests of other
// packages call it; every exported name ends in ForTest and no production
// file may reference one (TestNoProductionCallsTestHooks). Tests set up and
// read the native state only through these hooks and the read API
// (api_read.go), so the later task that moves the storage changes the
// functions here and never the tests. Today the hooks write the old maps.

import (
	"bytes"
	"fmt"
	"sort"

	"github.com/qwid-org/qwid-node/common"
)

// testShares holds the DEX shares set through SetSharesForTest: the old maps
// have no shares (Task 20 gives them a record). Guarded by dexRWMutex.
var testShares map[[2][common.AddressLength]byte]int64

// UseMemStoreForTest prepares an empty state for a test binary's TestMain. On
// the maps it is ResetStateForTest; Task 23 makes it bind a memory KV.
func UseMemStoreForTest() { ResetStateForTest() }

// ResetStateForTest empties accounts, binds, staking 0..255 (maps
// initialised), the DEX, the operator triggers and the pending-policy index,
// and bumps the staking generation.
func ResetStateForTest() {
	InitEmptyNativeState()
	dexRWMutex.Lock()
	testShares = nil
	dexRWMutex.Unlock()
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
	var before [256]map[[common.AddressLength]byte]bool
	for i, stakers := range stakersBefore {
		if stakers != nil {
			before[i] = make(map[[common.AddressLength]byte]bool, len(stakers))
			for addr, active := range stakers {
				before[i][addr] = active
			}
		}
	}
	var stk [256]StakingAccountsType
	for i := range stakingState {
		t := stakingState[i]
		m := make(map[[common.AddressLength]byte]StakingAccount, len(t.AllStakingAccounts))
		for k, v := range t.AllStakingAccounts {
			m[k] = cloneStakingAccount(v)
		}
		t.AllStakingAccounts = m
		stk[i] = t
	}
	stakingRWMutex.RUnlock()

	dexRWMutex.RLock()
	dex := DexAccountsType{AllDexAccounts: make(map[[common.AddressLength]byte]DexAccount, len(dexState.AllDexAccounts))}
	for k, v := range dexState.AllDexAccounts {
		if v.Balances != nil {
			b := make(map[[common.AddressLength]byte]CoinTokenDetails, len(v.Balances))
			for p, d := range v.Balances {
				b[p] = d
			}
			v.Balances = b
		}
		dex.AllDexAccounts[k] = v
	}
	shares := make(map[[2][common.AddressLength]byte]int64, len(testShares))
	for k, v := range testShares {
		shares[k] = v
	}
	dexRWMutex.RUnlock()

	return func() {
		accountsRWMutex.Lock()
		rows := familyRecords{}
		acc.ordered(func(typ byte, k string, v []byte) { rows.put(typ, k, v) })
		nativeAccounts.install(rows)
		accountsRWMutex.Unlock()
		stakingRWMutex.Lock()
		stakingState = stk
		liveStaking = *decoded(decodeStakingFamily(stakingDump))
		operatorTouched, stakersBefore = touched, before
		BumpStakingGeneration()
		stakingRWMutex.Unlock()
		dexRWMutex.Lock()
		dexState = dex
		testShares = shares
		dexRWMutex.Unlock()
	}
}

func cloneStakingAccount(sa StakingAccount) StakingAccount {
	sa.deposits = append([]HeightAmount(nil), sa.deposits...)
	sa.LockedAmount = append([]int64(nil), sa.LockedAmount...)
	sa.ReleasePerBlock = append([]int64(nil), sa.ReleasePerBlock...)
	sa.LockedInitBlock = append([]int64(nil), sa.LockedInitBlock...)
	if sa.LockSender != nil {
		sa.LockSender = append([]common.Address(nil), sa.LockSender...)
	}
	if sa.LockSlots != nil {
		sa.LockSlots = append([]byte(nil), sa.LockSlots...)
	}
	if sa.StakingDetails != nil {
		m := make(map[int64][]StakingDetail, len(sa.StakingDetails))
		for h, d := range sa.StakingDetails {
			m[h] = append([]StakingDetail(nil), d...)
		}
		sa.StakingDetails = m
	}
	return sa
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
	if e.AccPaid != (U128{}) {
		panic("SetStakingEntryForTest: AccPaid must be zero until Task 16")
	}
	sa := stakingAccountFromEntry(n, e)
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	if stakingState[n].AllStakingAccounts == nil {
		stakingState[n].AllStakingAccounts = map[[common.AddressLength]byte]StakingAccount{}
	}
	old := liveStaking.entry(n, e.Staker)
	if err := addStakingSupply(e.Stake-old.Stake, e.Rewards-old.Rewards); err != nil {
		panic(err)
	}
	if entryIsDefault(e) {
		delete(stakingState[n].AllStakingAccounts, e.Staker)
	} else {
		stakingState[n].AllStakingAccounts[e.Staker] = sa
	}
	if len(old.Deposits)+len(e.Deposits) == 0 {
		d := liveStaking.delegated[n]
		d.Total += e.Stake - old.Stake
		if old.Stake == 0 && e.Stake > 0 {
			d.Stakers++
		}
		if old.Stake > 0 && e.Stake == 0 {
			d.Stakers--
		}
		liveStaking.putEntry(n, e)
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
	t := &stakingState[n]
	if t.AllStakingAccounts == nil {
		t.AllStakingAccounts = map[[common.AddressLength]byte]StakingAccount{}
	}
	t.StakeChangedAt = d.StakeChangedAt
	t.Operator = d.Operator
	t.PendingOperator = d.PendingOperator
	t.PendingSince = d.PendingSince
	t.RandCommit = d.RandCommit
	t.RandCommitHeight = d.RandCommitHeight
	if n != 0 {
		syncDelegatedMetadata(n)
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

// SetPoolForTest stores the pool of token, keeping its provider balances.
// TotalShares must be 0 until Task 20.
func SetPoolForTest(token [common.AddressLength]byte, p Pool) {
	if p.TotalShares != 0 {
		panic("SetPoolForTest: TotalShares must be 0 until Task 20")
	}
	dexRWMutex.Lock()
	defer dexRWMutex.Unlock()
	if dexState.AllDexAccounts == nil {
		dexState.AllDexAccounts = map[[common.AddressLength]byte]DexAccount{}
	}
	d := dexState.AllDexAccounts[token]
	d.CoinPool, d.TokenPool = p.CoinPool, p.TokenPool
	d.TokenAddress = common.Address{ByteValue: token}
	dexState.AllDexAccounts[token] = d
}

// SetSharesForTest records z shares of provider in token's pool (a side table
// until Task 20 gives shares a record).
func SetSharesForTest(token, provider [common.AddressLength]byte, z int64) {
	dexRWMutex.Lock()
	defer dexRWMutex.Unlock()
	if testShares == nil {
		testShares = map[[2][common.AddressLength]byte]int64{}
	}
	testShares[[2][common.AddressLength]byte{token, provider}] = z
}

// SharesForTest reads what SetSharesForTest stored (0 when none).
func SharesForTest(token, provider [common.AddressLength]byte) int64 {
	dexRWMutex.RLock()
	defer dexRWMutex.RUnlock()
	return testShares[[2][common.AddressLength]byte{token, provider}]
}

// SetDexProviderForTest (transitional, deleted in Task 20) sets today's
// per-provider balances in token's DEX account.
func SetDexProviderForTest(token, provider [common.AddressLength]byte, coin, tokens int64) {
	dexRWMutex.Lock()
	defer dexRWMutex.Unlock()
	if dexState.AllDexAccounts == nil {
		dexState.AllDexAccounts = map[[common.AddressLength]byte]DexAccount{}
	}
	d := dexState.AllDexAccounts[token]
	if d.Balances == nil {
		d.Balances = map[[common.AddressLength]byte]CoinTokenDetails{}
	}
	d.Balances[provider] = CoinTokenDetails{CoinBalance: coin, TokenBalance: tokens}
	d.TokenAddress = common.Address{ByteValue: token}
	dexState.AllDexAccounts[token] = d
}

// DexProviderForTest (transitional, deleted in Task 20) reads them back.
func DexProviderForTest(token, provider [common.AddressLength]byte) (coin, tokens int64) {
	dexRWMutex.RLock()
	defer dexRWMutex.RUnlock()
	b := dexState.AllDexAccounts[token].Balances[provider]
	return b.CoinBalance, b.TokenBalance
}

// AllAccountsForTest is every stored account, sorted by address.
func AllAccountsForTest() []Account {
	return RootAccounts()
}

// AllStakingEntriesForTest is every entry of delegated account n, sorted by
// staker.
func AllStakingEntriesForTest(n int) []StakingEntry {
	stakingRWMutex.RLock()
	var out []StakingEntry
	if n >= 0 && n < len(stakingState) {
		for k, sa := range stakingState[n].AllStakingAccounts {
			e := entryFromOld(sa)
			e.Staker = k
			out = append(out, e)
		}
	}
	stakingRWMutex.RUnlock()
	sort.Slice(out, func(i, j int) bool { return bytes.Compare(out[i].Staker[:], out[j].Staker[:]) < 0 })
	return out
}

// CheckInvariantsForTest: here, the totals walk agrees with the delegated
// aggregates and every entry's five lock slices have one length. Task 26
// replaces the body with the offline checker's invariants.
func CheckInvariantsForTest() error {
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	var staked int64
	for n := range stakingState {
		for k, sa := range stakingState[n].AllStakingAccounts {
			l := len(sa.LockedAmount)
			if len(sa.ReleasePerBlock) != l || len(sa.LockedInitBlock) != l || len(sa.LockSender) != l || len(sa.LockSlots) != l {
				return fmt.Errorf("entry %x of delegated account %d: lock slices have lengths %d/%d/%d/%d/%d",
					k, n, l, len(sa.ReleasePerBlock), len(sa.LockedInitBlock), len(sa.LockSender), len(sa.LockSlots))
			}
		}
		d := delegatedLocked(n)
		var sum int64
		for _, sa := range stakingState[n].AllStakingAccounts {
			sum += sa.StakedBalance
		}
		if sum != d.Total {
			return fmt.Errorf("delegated account %d: total %d, entries sum to %d", n, d.Total, sum)
		}
		staked += d.Total
	}
	var walk int64
	for n := range stakingState {
		for _, sa := range stakingState[n].AllStakingAccounts {
			walk += sa.StakedBalance
		}
	}
	if walk != staked {
		return fmt.Errorf("staked totals disagree: %d and %d", walk, staked)
	}
	return nil
}

// PoolCountForTest is the number of stored DEX pools.
func PoolCountForTest() int {
	dexRWMutex.RLock()
	defer dexRWMutex.RUnlock()
	return len(dexState.AllDexAccounts)
}

// ReplaceLegacyStakersForTest installs raw legacy staking details for tests of
// the pre-record root encoding. Clone each entry to isolate the fixture.
func ReplaceLegacyStakersForTest(n int, entries []StakingAccount) {
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	records := make(map[[20]byte]StakingAccount, len(entries))
	for _, sa := range entries {
		records[sa.Address] = cloneStakingAccount(sa)
	}
	var ds, dr int64
	for _, sa := range records {
		ds += sa.StakedBalance
		dr += sa.StakingRewards
	}
	for _, sa := range stakingState[n].AllStakingAccounts {
		ds -= sa.StakedBalance
		dr -= sa.StakingRewards
	}
	if err := addStakingSupply(ds, dr); err != nil {
		panic(err)
	}
	stakingState[n].AllStakingAccounts = records
	rebuildStakingGroupForTest(n)
	BumpStakingGeneration()
}

func EnableAssertsForTest() { assertBalances = true }
func WritesForTest() uint64 {
	accountsRWMutex.RLock()
	defer accountsRWMutex.RUnlock()
	return nativeAccounts.writes
}

func rebuildStakingGroupForTest(n int) {
	var groups [256]StakingAccountsType
	groups[n] = stakingState[n]
	f := decoded(stakingFamilyFromGroups(&groups))
	for key := range liveStaking.rows[TypeStakingEntry] {
		if int(key[0]) == n {
			liveStaking.rows.put(TypeStakingEntry, key, nil)
		}
	}
	for k, b := range f.rows[TypeStakingEntry] {
		if liveStaking.rows == nil {
			liveStaking.rows = familyRecords{}
		}
		liveStaking.rows.put(TypeStakingEntry, k, b)
	}
	liveStaking.putDelegated(n, f.delegated[n])
}
