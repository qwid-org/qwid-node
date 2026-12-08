package account

import (
	"bytes"
	"fmt"
	"iter"
)

// recordStore reads immutable canonical values. The family lock protects a
// complete mutation, including its derived index and aggregate changes.
type recordStore struct{ kv KV }

func (s recordStore) read(rows familyRecords, typ byte, key string) []byte {
	if s.kv == nil {
		return rows[typ][key]
	}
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
func (s recordStore) write(rows *familyRecords, typ byte, key string, value []byte) bool {
	if s.kv == nil {
		if *rows == nil {
			*rows = familyRecords{}
		}
		return (*rows).put(typ, key, value)
	}
	if bytes.Equal(s.read(nil, typ, key), value) {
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
			size = 20
		case TypeRecoveryBind:
			size = 32
		case TypeDelegated:
			size = 1
		case TypeStakingEntry:
			size = 21
		case TypeDexShare:
			size = 40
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
		size = 28
	case TypeBindExpiryIndex:
		size = 40
	case TypeYoungLockIndex, TypePacingExpiryIndex:
		size = 29
	case TypeOperatorCandidateIndex:
		size = 37
	default:
		panic("unknown native index")
	}
	if len(key) != size || !bytes.Equal(value, IndexValue()) {
		raiseStorageFault(fmt.Errorf("invalid native index %02x/%x", typ, key))
	}
}

// records enumerates one family for explicit listing and assertion recounts.
func (s recordStore) records(rows familyRecords, typ byte, prefix []byte) iter.Seq2[string, []byte] {
	return func(yield func(string, []byte) bool) {
		if s.kv == nil {
			for k, v := range rows[typ] {
				if bytes.HasPrefix([]byte(k), prefix) && !yield(k, v) {
					return
				}
			}
			return
		}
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
func generationRead[T any](kv KV, read func() T) T {
	if kv == nil {
		return read()
	}
	gen := kv.Generation()
	result := read()
	if kv.Generation() == gen {
		return result
	}
	gen = kv.Generation()
	result = read()
	if kv.Generation() != gen {
		raiseStorageFault(fmt.Errorf("native state moved during read"))
	}
	return result
}
