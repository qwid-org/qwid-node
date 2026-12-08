package account

import (
	"sync"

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

var (
	boundStoreMu sync.RWMutex
	boundStore   KV
)

// BindStore binds the native key space account reads and writes. Nothing
// reads it yet (stage 3F Task 3); the typed getters and setters of later
// tasks do.
func BindStore(kv KV) {
	boundStoreMu.Lock()
	defer boundStoreMu.Unlock()
	boundStore = kv
}

// raiseStorageFault panics with the store's fault type: a failed read or an
// undecodable stored value is a local fault (design 11.6), turned into "no
// verdict" by blocks.GuardLocalFault, application's recover and the RPC.
func raiseStorageFault(err error) {
	panic(common.StorageError{Err: err})
}
