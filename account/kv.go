package account

import (
	"github.com/qwid-org/qwid-node/common"
)

// KV is the native key space of the state store as package account sees it
// (stage 3F, design section 15): records addressed by a type byte and a key,
// values never empty. It is implemented by stateDB.Store's NativeSpace and
// bound once by blocks.InitStateDB; account cannot import core/stateDB (that
// package imports account for the EVM balance bridge).
type KV interface {
	Get(typ byte, key []byte) (value []byte, found bool, err error)
	Put(typ byte, key, value []byte) error // value non-empty; error only stateDB.ErrStoreBroken
	Delete(typ byte, key []byte) error
	Scan(typ byte, prefix, after []byte, limit int) (keys, values [][]byte, err error) // ascending
	Generation() uint64                                                                // moves at Discard, rewind, persist
}

// BindStore installs a native store under all family locks. Startup calls
// ReloadMirrors before serving requests or applying blocks.
func BindStore(kv KV) {
	if kv == nil {
		panic("native store missing")
	}
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	dexRWMutex.Lock()
	defer dexRWMutex.Unlock()
	setStoreLocked(kv)
}

// raiseStorageFault panics with the store's fault type: a failed read or an
// undecodable stored value is a local fault (design 11.6), turned into "no
// verdict" by blocks.GuardLocalFault, application's recover and the RPC.
func raiseStorageFault(err error) {
	panic(common.StorageError{Err: err})
}
