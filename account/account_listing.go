package account

import (
	"bytes"
	"github.com/qwid-org/qwid-node/common"

	"sort"
)

func sortedNativeAddresses[V any](records map[[common.AddressLength]byte]V) [][common.AddressLength]byte {
	keys := make([][common.AddressLength]byte, 0, len(records))
	for k := range records {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return bytes.Compare(keys[i][:], keys[j][:]) < 0 })
	return keys
}

func RootAccounts() []Account {
	accountsRWMutex.RLock()
	defer accountsRWMutex.RUnlock()
	var out []Account
	height := common.GetHeight()
	for k := range nativeAccounts.records(TypeAccount, nil) {
		a := nativeAccounts.normalised([common.AddressLength]byte([]byte(k)), height)
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return bytes.Compare(out[i].Address[:], out[j].Address[:]) < 0 })
	return out
}
