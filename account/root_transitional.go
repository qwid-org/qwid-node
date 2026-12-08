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

// RootAccounts snapshots accounts in the address order used by the legacy root.
func RootAccounts() []Account {
	AccountsRWMutex.RLock()
	defer AccountsRWMutex.RUnlock()
	out := make([]Account, 0, len(Accounts.AllAccounts))
	for _, k := range sortedNativeAddresses(Accounts.AllAccounts) {
		a := cloneAccount(Accounts.AllAccounts[k])
		a.Address = k
		out = append(out, a)
	}
	return out
}

func RootRecoveryBinds() (keys [][32]byte, binds []RecoveryBind) {
	AccountsRWMutex.RLock()
	defer AccountsRWMutex.RUnlock()
	keys = SortRecoveryBindKeys(Accounts.RecoveryBinds)
	for _, k := range keys {
		binds = append(binds, Accounts.RecoveryBinds[k])
	}
	return
}

type RootStakingID struct {
	ID      int
	Record  Delegated
	Entries []StakingAccount
}

func RootStaking() []RootStakingID {
	StakingRWMutex.RLock()
	defer StakingRWMutex.RUnlock()
	var out []RootStakingID
	for n := range StakingAccounts {
		records := StakingAccounts[n].AllStakingAccounts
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
	DexRWMutex.RLock()
	defer DexRWMutex.RUnlock()
	records := DexAccounts.AllDexAccounts
	out := make([]RootDexPool, 0, len(records))
	for _, k := range sortedNativeAddresses(records) {
		d := records[k]
		d.Balances = maps.Clone(d.Balances)
		out = append(out, RootDexPool{k, d})
	}
	return out
}
