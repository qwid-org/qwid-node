package account

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"maps"
	"math"
	"slices"
)

// familyRecords holds canonical record values until the switch to NativeSpace.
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

func decodeFamilySnapshot(data []byte, validate func(byte, []byte, []byte) error) (familyRecords, error) {
	r := recReader{b: data}
	count := r.u32()
	if r.err != nil || uint64(count) > uint64(len(data)-4)/8 {
		return nil, fmt.Errorf("invalid family snapshot count")
	}
	rows := make(familyRecords)
	var previousType byte
	var previousKey string
	for i := uint32(0); i < count; i++ {
		typ := r.u8()
		key := r.take(int(r.u16()))
		size := r.u32()
		if size == 0 || uint64(size) > uint64(math.MaxInt) {
			return nil, fmt.Errorf("invalid snapshot record length at %d", i)
		}
		value := r.take(int(size))
		if r.err != nil {
			return nil, r.err
		}
		k := string(key)
		if i > 0 && (typ < previousType || (typ == previousType && k <= previousKey)) {
			return nil, fmt.Errorf("unordered snapshot record at %d", i)
		}
		if err := validate(typ, key, value); err != nil {
			return nil, fmt.Errorf("snapshot record %02x/%x: %w", typ, key, err)
		}
		rows.put(typ, k, value)
		previousType, previousKey = typ, k
	}
	if err := r.done(); err != nil {
		return nil, err
	}
	return rows, nil
}

func validateAccountRecord(typ byte, key, value []byte) error {
	switch typ {
	case TypeAccount:
		if len(key) == 20 {
			_, err := DecodeAccount([20]byte(key), value)
			return err
		}
	case TypeRecoveryBind:
		if len(key) == 32 {
			_, err := DecodeRecoveryBind(value)
			return err
		}
	case TypeSchemeBreaks:
		if len(key) == 0 {
			_, err := DecodeSchemeBreaks(value)
			return err
		}
	case TypeSupplyTotals:
		if len(key) == 0 {
			_, err := DecodeSupplyTotals(value)
			return err
		}
	case TypeHistoryCounters:
		if len(key) == 20 {
			_, err := DecodeCounters(value)
			return err
		}
	}
	return fmt.Errorf("invalid account family type %02x or key length %d", typ, len(key))
}
