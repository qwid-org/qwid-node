package account

import (
	"bytes"
	"encoding/binary"
	"maps"
	"math"
	"slices"
)

// familyRecords is used only by the in-memory test store and test snapshots.
type familyRecords map[byte]map[string][]byte

func (m familyRecords) put(typ byte, key string, value []byte) bool {
	old := m[typ]
	if bytes.Equal(old[key], value) {
		return false
	}
	if len(value) == 0 {
		delete(old, key)
		if len(old) == 0 {
			delete(m, typ)
		}
		return true
	}
	if old == nil {
		old = make(map[string][]byte)
		m[typ] = old
	}
	old[key] = bytes.Clone(value)
	return true
}

func (m familyRecords) ordered(visit func(byte, string, []byte)) {
	for _, typ := range slices.Sorted(maps.Keys(m)) {
		group := m[typ]
		for _, key := range slices.Sorted(maps.Keys(group)) {
			visit(typ, key, group[key])
		}
	}
}

func encodeFamilySnapshot(m familyRecords) []byte {
	out := make([]byte, 4)
	var count uint64
	m.ordered(func(typ byte, key string, value []byte) {
		count++
		if count > math.MaxUint32 || len(key) > math.MaxUint16 || uint64(len(value)) > math.MaxUint32 || len(value) == 0 {
			panic("invalid family snapshot record size")
		}
		out = append(out, typ)
		out = binary.LittleEndian.AppendUint16(out, uint16(len(key)))
		out = append(out, key...)
		out = binary.LittleEndian.AppendUint32(out, uint32(len(value)))
		out = append(out, value...)
	})
	binary.LittleEndian.PutUint32(out, uint32(count))
	return out
}
