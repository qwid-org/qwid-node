package stateDB

// The native key space of the store (stage 3F design sec. 1.1, 1.2, 12.1):
// the native state (accounts, staking, DEX and their node-local indexes) as
// typed records beside the EVM state, in the same overlay-over-backend
// engine.
//
//	NV type(1)+record key  -> record value, never empty
//	NT NodeKeySuffix       -> native-tree node (native_root.go)
//
// The engine knows a type only by its range: 0x01..0x3F COMMITTED (a leaf of
// the native tree), 0x40..0xFF LOCAL (no leaf); both are overlaid. Type 0x00
// is refused. Package account owns the meaning of the bytes.
//
// Layers, read top down: the OVERLAY - per record its backend value (base),
// its current value (cur) and the value the tree holds (tree); an entry
// whose cur equals its base is CLEAN (no leaf change, no batch key, no undo
// item) - then a bounded, least-recently-used read cache of backend values
// (absent keys included), then the backend.
//
// Locking: NativeSpace.mu (RWMutex) guards the overlay maps, the read cache
// and the generation. Get and Scan take it shared; Put and Delete take it
// exclusively for the map update. Only the WRITER ROLE (common.BlockMutex
// in the node) calls Put, Delete, NativeRoot and Store.Discard; readers may
// run beside it. A backend read runs with no lock held. The tree-node
// buffer is touched by the writer only.
//
// THE FENCE: a read that misses the overlay and the cache notes the
// generation under the shared lock, reads the backend with no lock held,
// and inserts the result into the cache under the exclusive lock only if
// the generation is unchanged and the key is in neither the overlay nor the
// cache; otherwise it drops the result and starts again. Store.Discard
// moves the generation (so will the persist fold and the rewind, Task 2),
// so no value read before them enters the cache after them.
//
// Stage 3F Task 1: the space is in memory only - nothing persists it yet,
// and a Persist or rewind of the store discards it with the EVM overlay.

import (
	"bytes"
	"container/list"
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/qwid-org/qwid-node/common"
)

// NativeLocalTypeMin is the first LOCAL record type: types 0x01..0x3F are
// committed (in the native tree), 0x40..0xFF local; 0x00 is no type.
const NativeLocalTypeMin byte = 0x40

// nativeCacheDefaultRecords bounds the read cache (records, absent ones
// included).
const nativeCacheDefaultRecords = 262144

// nativeScanPage bounds one backend listing of Scan.
const nativeScanPage = 1024

// nativeEntry is one record in the overlay. A nil value is an absent
// record (a stored value is never empty).
type nativeEntry struct {
	base, cur, tree []byte
}

// nativeCacheItem is one read-cache record: the backend value of k (nil:
// absent).
type nativeCacheItem struct {
	k string
	v []byte
}

// NativeSpace is the native key space of a Store.
type NativeSpace struct {
	b Backend

	mu         sync.RWMutex
	broken     error  // the store's ErrStoreBroken error, once it broke
	generation uint64 // moved by Discard (and, Task 2, the persist fold and the rewind)
	// entries is the overlay by mapKey(type, key).
	entries map[string]*nativeEntry
	// stale holds the committed keys whose cur may differ from tree.
	stale map[string]struct{}
	// baseRoot is the tree root the backend holds; root the root with every
	// committed entry at its tree value.
	baseRoot, root Ref
	nodes          map[string]nodeEntry // buffered NT nodes by NodeKeySuffix (writer only)

	// The read cache: cache is read under mu (shared) and changed under mu
	// (exclusive); the recency list is also moved by readers, under lruMu.
	cacheSize int
	cache     map[string]*list.Element
	lruMu     sync.Mutex
	lru       *list.List // of *nativeCacheItem, most recent first
}

func newNativeSpace(b Backend) *NativeSpace {
	n := &NativeSpace{b: b, cacheSize: nativeCacheDefaultRecords}
	n.clear()
	return n
}

// Native returns the native key space of the store.
func (s *Store) Native() *NativeSpace { return s.native }

// committedType reports whether records of typ are leaves of the native
// tree.
func committedType(typ byte) bool { return typ != 0 && typ < NativeLocalTypeMin }

func checkNativeType(typ byte) error {
	if typ == 0 {
		return errors.New("native store: type 0x00 is not a record type")
	}
	return nil
}

// mapKey is the overlay and cache key of (typ, key): typ || key.
func mapKey(typ byte, key []byte) string {
	b := make([]byte, 0, 1+len(key))
	b = append(b, typ)
	return string(append(b, key...))
}

// valueKey is the backend key of the record with map key k: NV || k.
func valueKey(k string) []byte {
	return prefixed(common.NativeValueDBPrefix, []byte(k))
}

// equalValue compares two values, nil (absent) included. A stored value is
// never empty, so bytes.Equal's nil == empty does not matter.
func equalValue(a, b []byte) bool {
	if (a == nil) != (b == nil) {
		return false
	}
	return bytes.Equal(a, b)
}

func copyValue(v []byte) []byte {
	if v == nil {
		return nil
	}
	return append([]byte{}, v...)
}

// clear drops the overlay, the node buffer and the read cache and moves the
// generation. Under n.mu (exclusive), or before the space is shared.
func (n *NativeSpace) clear() {
	n.entries = map[string]*nativeEntry{}
	n.stale = map[string]struct{}{}
	n.nodes = map[string]nodeEntry{}
	n.root = n.baseRoot
	n.cache = map[string]*list.Element{}
	n.lru = list.New()
	n.generation++
}

// discard is the native side of Store.clearOverlay.
func (n *NativeSpace) discard() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.clear()
}

// setBroken records the store's ErrStoreBroken error: every later call
// returns it.
func (n *NativeSpace) setBroken(err error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.broken = err
}

// Generation is a number that moves whenever values read earlier may no
// longer be the space's (Discard; Task 2: a persist point, a rewind). It
// never moves on Put or Delete.
func (n *NativeSpace) Generation() uint64 {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return n.generation
}

// SetCacheSizeForTest bounds the read cache to records entries (0: no
// cache), evicting the least recently used ones now.
func (n *NativeSpace) SetCacheSizeForTest(records int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if records < 0 {
		records = 0
	}
	n.cacheSize = records
	n.evictLocked()
}

// ---- the read cache (callers hold n.mu) ----

// cacheGet returns the cached backend value of k and marks it the most
// recent. Under n.mu, shared or exclusive.
func (n *NativeSpace) cacheGet(k string) (v []byte, ok bool) {
	el, ok := n.cache[k]
	if !ok {
		return nil, false
	}
	n.lruMu.Lock()
	n.lru.MoveToFront(el)
	n.lruMu.Unlock()
	return el.Value.(*nativeCacheItem).v, true
}

// cacheInsert caches the backend value of k. Under n.mu (exclusive); k is
// in neither the overlay nor the cache.
func (n *NativeSpace) cacheInsert(k string, v []byte) {
	if n.cacheSize == 0 {
		return
	}
	n.lruMu.Lock()
	n.cache[k] = n.lru.PushFront(&nativeCacheItem{k: k, v: v})
	n.lruMu.Unlock()
	n.evictLocked()
}

// cacheRemove drops k from the cache. Under n.mu (exclusive).
func (n *NativeSpace) cacheRemove(k string) {
	if el, ok := n.cache[k]; ok {
		n.lruMu.Lock()
		n.lru.Remove(el)
		n.lruMu.Unlock()
		delete(n.cache, k)
	}
}

// evictLocked drops the least recently used records beyond the bound.
// Under n.mu (exclusive).
func (n *NativeSpace) evictLocked() {
	n.lruMu.Lock()
	defer n.lruMu.Unlock()
	for n.lru.Len() > n.cacheSize {
		el := n.lru.Back()
		n.lru.Remove(el)
		delete(n.cache, el.Value.(*nativeCacheItem).k)
	}
}

// readBackend reads the stored value of k (nil: absent). An empty stored
// value is a corrupted record, never "absent".
func (n *NativeSpace) readBackend(k string) ([]byte, error) {
	key := valueKey(k)
	v, found, err := n.b.GetOptional(key)
	if err != nil {
		return nil, fmt.Errorf("native store: reading %x: %w", key, err)
	}
	if !found {
		return nil, nil
	}
	if len(v) == 0 {
		return nil, fmt.Errorf("native store: key %x holds an empty value", key)
	}
	return v, nil
}

// ---- reads ----

// get returns the current value of k (nil: absent), the caller's copy.
func (n *NativeSpace) get(k string) ([]byte, error) {
	for {
		n.mu.RLock()
		if n.broken != nil {
			err := n.broken
			n.mu.RUnlock()
			return nil, err
		}
		if e, ok := n.entries[k]; ok {
			v := copyValue(e.cur)
			n.mu.RUnlock()
			return v, nil
		}
		if v, ok := n.cacheGet(k); ok {
			n.mu.RUnlock()
			return copyValue(v), nil
		}
		gen := n.generation
		n.mu.RUnlock()

		v, err := n.readBackend(k) // no lock held
		if err != nil {
			return nil, err
		}

		n.mu.Lock()
		_, inOverlay := n.entries[k]
		_, inCache := n.cache[k]
		if n.generation == gen && !inOverlay && !inCache {
			n.cacheInsert(k, v)
			n.mu.Unlock()
			return copyValue(v), nil
		}
		n.mu.Unlock() // the fence: drop the read and start again
	}
}

// Get returns the value of record (typ, key): (nil, false, nil) when it is
// absent. The value is the caller's copy. A failed backend read, or a
// stored value that is empty, is an error (a local storage fault).
func (n *NativeSpace) Get(typ byte, key []byte) (value []byte, found bool, err error) {
	if err := checkNativeType(typ); err != nil {
		return nil, false, err
	}
	v, err := n.get(mapKey(typ, key))
	if err != nil {
		return nil, false, err
	}
	return v, v != nil, nil
}

// Scan returns, in ascending key order, at most limit records of type typ
// whose key starts with prefix and sorts strictly after after (from the
// first such key when after is empty - so the empty key cannot be named as
// after): the overlay merged with the backend, deleted records skipped. Keys are returned without the NV+type
// prefix; values are the caller's copies.
func (n *NativeSpace) Scan(typ byte, prefix, after []byte, limit int) (keys, values [][]byte, err error) {
	if err := checkNativeType(typ); err != nil {
		return nil, nil, err
	}
	if limit <= 0 {
		return nil, nil, nil
	}
	// The overlay's records in range, sorted.
	type ovRec struct {
		key []byte
		cur []byte
	}
	var ov []ovRec
	n.mu.RLock()
	if n.broken != nil {
		err := n.broken
		n.mu.RUnlock()
		return nil, nil, err
	}
	for k, e := range n.entries {
		if k[0] != typ {
			continue
		}
		rel := []byte(k[1:])
		if bytes.HasPrefix(rel, prefix) && (len(after) == 0 || bytes.Compare(rel, after) > 0) {
			ov = append(ov, ovRec{rel, copyValue(e.cur)})
		}
	}
	n.mu.RUnlock()
	sort.Slice(ov, func(i, j int) bool { return bytes.Compare(ov[i].key, ov[j].key) < 0 })

	full := prefixed(common.NativeValueDBPrefix, []byte{typ}, prefix)
	strip := len(common.NativeValueDBPrefix) + 1
	page := limit
	if page > nativeScanPage {
		page = nativeScanPage
	}
	emit := func(key, value []byte) {
		keys = append(keys, key)
		values = append(values, value)
	}
	// The backend is listed after cursor (a relative key) when hasCursor;
	// a page's last key may be the empty key, so emptiness is no marker.
	cursor, hasCursor := after, len(after) > 0
	oi := 0
	for len(keys) < limit {
		// KeysAfter seeks to its after argument: one below the prefix
		// would end the listing at once (RocksDB), so it starts from the
		// prefix instead - every key under the prefix sorts after it.
		var bAfter []byte
		if hasCursor && bytes.Compare(cursor, prefix) >= 0 {
			bAfter = prefixed(common.NativeValueDBPrefix, []byte{typ}, cursor)
		}
		listed, err := n.b.KeysAfter(full, bAfter, page)
		if err != nil {
			return nil, nil, fmt.Errorf("native store: listing %x: %w", full, err)
		}
		exhausted := len(listed) < page
		bk := make([][]byte, len(listed))
		for i, k := range listed {
			if len(k) < len(full) || !bytes.Equal(k[:len(full)], full) {
				return nil, nil, fmt.Errorf("native store: listing %x returned key %x", full, k)
			}
			bk[i] = k[strip:]
		}
		// Merge this page with the overlay records up to its last key (all
		// of them once the backend is exhausted).
		var upper []byte
		if !exhausted {
			upper = bk[len(bk)-1]
		}
		bi := 0
		for len(keys) < limit {
			ovOK := oi < len(ov) && (exhausted || bytes.Compare(ov[oi].key, upper) <= 0)
			bOK := bi < len(bk)
			switch {
			case !ovOK && !bOK:
			case ovOK && (!bOK || bytes.Compare(ov[oi].key, bk[bi]) <= 0):
				if bOK && bytes.Equal(ov[oi].key, bk[bi]) {
					bi++ // the overlay decides
				}
				if ov[oi].cur != nil {
					emit(ov[oi].key, ov[oi].cur)
				}
				oi++
				continue
			default:
				v, err := n.get(mapKey(typ, bk[bi]))
				if err != nil {
					return nil, nil, err
				}
				if v != nil {
					emit(bk[bi], v)
				}
				bi++
				continue
			}
			break
		}
		if exhausted {
			break
		}
		cursor, hasCursor = upper, true
	}
	return keys, values, nil
}

// ---- writes (overlay only; writer role) ----

// Put sets record (typ, key) to value. An empty value and type 0x00 are
// refused; on a broken store the ErrStoreBroken error is returned.
func (n *NativeSpace) Put(typ byte, key, value []byte) error {
	if err := checkNativeType(typ); err != nil {
		return err
	}
	if len(value) == 0 {
		return fmt.Errorf("native store: an empty value for type %#x key %x (a record is never empty; Delete removes it)", typ, key)
	}
	return n.write(mapKey(typ, key), append([]byte{}, value...))
}

// Delete removes record (typ, key); deleting an absent record is no error.
func (n *NativeSpace) Delete(typ byte, key []byte) error {
	if err := checkNativeType(typ); err != nil {
		return err
	}
	return n.write(mapKey(typ, key), nil)
}

// write sets the current value of k (nil: absent), creating its overlay
// entry from the cache or the backend.
func (n *NativeSpace) write(k string, v []byte) error {
	for {
		n.mu.Lock()
		if n.broken != nil {
			err := n.broken
			n.mu.Unlock()
			return err
		}
		if e, ok := n.entries[k]; ok {
			e.cur = v
			n.markStaleLocked(k)
			n.mu.Unlock()
			return nil
		}
		if base, ok := n.cacheGet(k); ok {
			n.cacheRemove(k) // the overlay shadows it now
			n.newEntryLocked(k, base, v)
			n.mu.Unlock()
			return nil
		}
		gen := n.generation
		n.mu.Unlock()

		base, err := n.readBackend(k) // no lock held
		if err != nil {
			return err
		}

		n.mu.Lock()
		_, inOverlay := n.entries[k]
		_, inCache := n.cache[k]
		if n.generation == gen && !inOverlay && !inCache {
			n.newEntryLocked(k, base, v)
			n.mu.Unlock()
			return nil
		}
		n.mu.Unlock()
	}
}

// newEntryLocked adds the overlay entry of k. Under n.mu (exclusive).
func (n *NativeSpace) newEntryLocked(k string, base, cur []byte) {
	n.entries[k] = &nativeEntry{base: base, cur: cur, tree: base}
	n.markStaleLocked(k)
}

// markStaleLocked notes that the tree may be behind k. Under n.mu
// (exclusive).
func (n *NativeSpace) markStaleLocked(k string) {
	if committedType(k[0]) {
		n.stale[k] = struct{}{}
	}
}
