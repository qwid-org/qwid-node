package account

import (
	"bytes"
	"slices"
	"sync"
)

// memoryKV backs isolated tests below the dependency boundary of stateDB.
type memoryKV struct {
	mu   sync.RWMutex
	rows familyRecords
}

func (m *memoryKV) Generation() uint64 { return 0 }
func (m *memoryKV) Get(t byte, k []byte) ([]byte, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	v, ok := m.rows[t][string(k)]
	return bytes.Clone(v), ok, nil
}
func (m *memoryKV) Put(t byte, k, v []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows.put(t, string(k), v)
	return nil
}
func (m *memoryKV) Delete(t byte, k []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows.put(t, string(k), nil)
	return nil
}
func (m *memoryKV) Scan(t byte, prefix, after []byte, limit int) ([][]byte, [][]byte, error) {
	if limit <= 0 {
		return nil, nil, nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	var ordered []string
	for k := range m.rows[t] {
		if bytes.HasPrefix([]byte(k), prefix) && (len(after) == 0 || k > string(after)) {
			ordered = append(ordered, k)
		}
	}
	slices.Sort(ordered)
	var keys, values [][]byte
	for _, k := range ordered[:min(len(ordered), limit)] {
		keys = append(keys, []byte(k))
		values = append(values, bytes.Clone(m.rows[t][k]))
	}
	return keys, values, nil
}
