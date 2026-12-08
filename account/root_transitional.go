package account

import (
	"bytes"
	"maps"
	"sort"
)

func sortedNativeAddresses[V any](records map[[20]byte]V) [][20]byte {
	keys := make([][20]byte, 0, len(records))
	for k := range records {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return bytes.Compare(keys[i][:], keys[j][:]) < 0 })
	return keys
}

// WalkAccountRoot visits the committed account-family records in wire order.
func WalkAccountRoot(count func(int), visit func(byte, string, []byte)) {
	accountsRWMutex.RLock()
	rows := nativeAccounts.records(false)
	accountsRWMutex.RUnlock()
	n := 0
	for _, group := range rows {
		n += len(group)
	}
	count(n)
	rows.ordered(visit)
}

// RootAccounts snapshots accounts in the address order used by the legacy root.
func RootAccounts() []Account {
	accountsRWMutex.RLock()
	defer accountsRWMutex.RUnlock()
	out := make([]Account, 0, len(nativeAccounts.AllAccounts))
	for _, k := range sortedNativeAddresses(nativeAccounts.AllAccounts) {
		a := cloneAccount(nativeAccounts.AllAccounts[k])
		a.Address = k
		out = append(out, a)
	}
	return out
}

func RootRecoveryBinds() (keys [][32]byte, binds []RecoveryBind) {
	accountsRWMutex.RLock()
	defer accountsRWMutex.RUnlock()
	keys = SortRecoveryBindKeys(nativeAccounts.RecoveryBinds)
	for _, k := range keys {
		binds = append(binds, nativeAccounts.RecoveryBinds[k])
	}
	return
}

type RootStakingID struct {
	ID      int
	Record  Delegated
	Entries []StakingAccount
}

func RootStaking() []RootStakingID {
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	var out []RootStakingID
	for n := range stakingState {
		records := stakingState[n].AllStakingAccounts
		if len(records) == 0 {
			continue
		}
		group := RootStakingID{ID: n, Record: delegatedLocked(n), Entries: make([]StakingAccount, 0, len(records))}
		for _, k := range sortedNativeAddresses(records) {
			sa := cloneStakingAccount(records[k])
			sa.Address = k
			group.Entries = append(group.Entries, sa)
		}
		out = append(out, group)
	}
	return out
}

type RootDexPool struct {
	Token [20]byte
	Pool  DexAccount
}

func RootDex() []RootDexPool {
	dexRWMutex.RLock()
	defer dexRWMutex.RUnlock()
	records := dexState.AllDexAccounts
	out := make([]RootDexPool, 0, len(records))
	for _, k := range sortedNativeAddresses(records) {
		d := records[k]
		d.Balances = maps.Clone(d.Balances)
		out = append(out, RootDexPool{k, d})
	}
	return out
}
