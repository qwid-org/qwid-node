package stateDB

// Storage backends of the EVM store (stage 2D design sec. 3): the RocksDB
// database of the node, and a sorted in-memory map for tests. Both answer
// the same three calls; Write is atomic.

import (
	"bytes"
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/qwid-org/qwid-node/database"
)

// KV is one key/value pair of a write.
type KV struct{ Key, Value []byte }

// Backend is the storage under the EVM store.
//
// GetOptional tells an absent key (found = false, err = nil) from a failed
// read (err != nil). KeysAfter returns at most limit keys under prefix that
// sort strictly after after (from the first key when after is empty), in
// order. Write applies deletes, then puts, all or nothing; tag names the
// write for test fault hooks and has no other effect.
type Backend interface {
	GetOptional(key []byte) ([]byte, bool, error)
	KeysAfter(prefix, after []byte, limit int) ([][]byte, error)
	Write(tag string, puts []KV, deletes [][]byte) error
}

// dbBackend is a Backend over the node's RocksDB database.
type dbBackend struct{ db *database.BlockchainDB }

// NewDBBackend returns a Backend over db: one tagged database.Batch per Write.
func NewDBBackend(db *database.BlockchainDB) Backend { return &dbBackend{db: db} }

func (d *dbBackend) GetOptional(key []byte) ([]byte, bool, error) {
	if d.db == nil {
		return nil, false, errors.New("evm store: no database")
	}
	return d.db.GetOptional(key)
}

func (d *dbBackend) KeysAfter(prefix, after []byte, limit int) ([][]byte, error) {
	if d.db == nil {
		return nil, errors.New("evm store: no database")
	}
	return d.db.KeysAfter(prefix, after, limit)
}

func (d *dbBackend) Write(tag string, puts []KV, deletes [][]byte) error {
	if d.db == nil {
		return errors.New("evm store: no database")
	}
	b := database.NewBatch()
	b.SetTag(tag)
	for _, k := range deletes {
		b.Delete(k)
	}
	for _, kv := range puts {
		b.Put(kv.Key, kv.Value)
	}
	return d.db.CommitBatch(b)
}

// MemBackend is a Backend over a sorted in-memory map, for tests. A node
// binary never selects it.
type MemBackend struct {
	mu    sync.Mutex
	data  map[string][]byte
	fault database.BatchFault
	// readHook, when set, is called by GetOptional with the key after the
	// read and with no lock held (a test pauses a reader there).
	readHook func(key []byte)
}

// NewMemBackend returns an empty memory backend.
func NewMemBackend() *MemBackend { return &MemBackend{data: map[string][]byte{}} }

func (m *MemBackend) GetOptional(key []byte) ([]byte, bool, error) {
	m.mu.Lock()
	v, ok := m.data[string(key)]
	if ok {
		v = append([]byte{}, v...)
	}
	hook := m.readHook
	m.mu.Unlock()
	if hook != nil {
		hook(key)
	}
	if !ok {
		return nil, false, nil
	}
	return v, true, nil
}

// SetReadHookForTest makes every later GetOptional call hook(key) after its
// read, before it returns, with no lock of the backend held; nil removes
// the hook.
func (m *MemBackend) SetReadHookForTest(hook func(key []byte)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.readHook = hook
}

func (m *MemBackend) KeysAfter(prefix, after []byte, limit int) ([][]byte, error) {
	if len(prefix) == 0 {
		return nil, errors.New("prefix cannot be empty")
	}
	if limit <= 0 {
		return [][]byte{}, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var keys []string
	for k := range m.data {
		if bytes.HasPrefix([]byte(k), prefix) && (len(after) == 0 || k > string(after)) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	if len(keys) > limit {
		keys = keys[:limit]
	}
	out := make([][]byte, len(keys))
	for i, k := range keys {
		out[i] = []byte(k)
	}
	return out, nil
}

func (m *MemBackend) Write(tag string, puts []KV, deletes [][]byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	fault := m.fault
	m.fault = database.BatchFaultNone
	if fault == database.BatchFaultBeforeWrite {
		return fmt.Errorf("injected write fault before write (tag %q)", tag)
	}
	for _, k := range deletes {
		delete(m.data, string(k))
	}
	for _, kv := range puts {
		m.data[string(kv.Key)] = append([]byte{}, kv.Value...)
	}
	if fault == database.BatchFaultAfterWrite {
		return fmt.Errorf("injected write fault after write (tag %q)", tag)
	}
	return nil
}

// FailNextWrite makes the next Write fail as f says (before the write:
// nothing applied; after it: everything applied, error still returned).
func (m *MemBackend) FailNextWrite(f database.BatchFault) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fault = f
}

func (m *MemBackend) pendingFault() database.BatchFault {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.fault
}

// Dump returns a copy of every key under prefixes (all keys when none is
// given).
func (m *MemBackend) Dump(prefixes ...[2]byte) map[string][]byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string][]byte{}
	for k, v := range m.data {
		keep := len(prefixes) == 0
		for _, p := range prefixes {
			if len(k) >= 2 && k[0] == p[0] && k[1] == p[1] {
				keep = true
				break
			}
		}
		if keep {
			out[k] = append([]byte{}, v...)
		}
	}
	return out
}
