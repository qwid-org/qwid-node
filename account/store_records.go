package account

import (
	"bytes"
	"fmt"
	"iter"
	"sync/atomic"

	"github.com/qwid-org/qwid-node/common"
)

// recordStore reads immutable canonical values. The family lock protects a
// complete mutation, including its derived index and aggregate changes.
type recordStore struct{ kv KV }

func (s recordStore) read(typ byte, key string) []byte {

	v, found, err := s.kv.Get(typ, []byte(key))
	if err != nil {
		raiseStorageFault(err)
	}
	if found && len(v) == 0 {
		raiseStorageFault(fmt.Errorf("empty native record %02x/%x", typ, key))
	}
	if !found {
		return nil
	}
	return v
}
func (s recordStore) write(typ byte, key string, value []byte) bool {
	AssertWriterRole()

	if bytes.Equal(s.read(typ, key), value) {
		return false
	}
	var err error
	if value == nil {
		err = s.kv.Delete(typ, []byte(key))
	} else {
		err = s.kv.Put(typ, []byte(key), value)
	}
	if err != nil {
		raiseStorageFault(err)
	}
	return true
}
func (s recordStore) page(typ byte, prefix, after []byte, limit int) ([][]byte, [][]byte) {
	k, v, err := s.kv.Scan(typ, prefix, after, limit)
	if err != nil {
		raiseStorageFault(err)
	}
	for i, key := range k {
		size := 0
		switch typ {
		case TypeAccount, TypeDexPool, TypeHistoryCounters:
			size = common.AddressLength
		case TypeRecoveryBind, TypeEscrowCredit:
			size = 32
		case TypeDelegated:
			size = 1
		case TypeStakingEntry:
			size = 1 + common.AddressLength
		case TypeDexShare:
			size = 2 * common.AddressLength
		case TypeSupplyTotals, TypeSchemeBreaks:
		default:
			validateIndex(typ, key, v[i])
			continue
		}
		if len(key) != size || (typ == TypeDelegated || typ == TypeStakingEntry) && key[0] == 0 {
			raiseStorageFault(fmt.Errorf("invalid native key %02x/%x", typ, key))
		}
	}
	return k, v
}

func validateIndex(typ byte, key, value []byte) {
	var size int
	switch typ {
	case TypePolicyDueIndex:
		size = 8 + common.AddressLength
	case TypeBindExpiryIndex:
		size = 40
	case TypeYoungLockIndex, TypePacingExpiryIndex, TypeLockExpiryIndex:
		size = 9 + common.AddressLength
	case TypeOperatorCandidateIndex:
		size = 17 + common.AddressLength
	default:
		panic("unknown native index")
	}
	if len(key) != size || !bytes.Equal(value, IndexValue()) {
		raiseStorageFault(fmt.Errorf("invalid native index %02x/%x", typ, key))
	}
}

// records enumerates one family for explicit listing and assertion recounts.
func (s recordStore) records(typ byte, prefix []byte) iter.Seq2[string, []byte] {
	return func(yield func(string, []byte) bool) {

		var cursor []byte
		for {
			keys, values := s.page(typ, prefix, cursor, 256)
			for i, key := range keys {
				if !yield(string(key), values[i]) {
					return
				}
			}
			if len(keys) < 256 {
				return
			}
			cursor = keys[len(keys)-1]
		}
	}
}

// A store rewind replaces records and then reloads the decoded mirrors. Mark
// that whole interval so an RPC reader can detect it without waiting for hashing.
var restoreRevision atomic.Uint64

// BeginStateRestore is called under the block writer lock. Its returned
// function ends the transition after the mirrors have been published.
func BeginStateRestore() func() {
	restoreRevision.Add(1)
	return func() { restoreRevision.Add(1) }
}

func generationRead[T any](kv KV, read func() T) T {
	if kv == nil {
		return read()
	}
	for attempt := 0; attempt < 2; attempt++ {
		revision := restoreRevision.Load()
		if revision%2 == 1 {
			continue
		}
		generation := kv.Generation()
		result := read()
		if kv.Generation() == generation && restoreRevision.Load() == revision {
			return result
		}
	}
	raiseStorageFault(fmt.Errorf("native state moved during read"))
	var zero T
	return zero
}
