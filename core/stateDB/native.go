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
// in the node) calls Put, Delete, NativeRoot, Store.Discard, Store.Persist
// and the rewind; readers may run beside it. While a rewind is prepared,
// Put and Delete are refused (as the EVM setters). A backend read runs with no lock held. The tree-node
// buffer is touched by the writer only.
//
// THE FENCE: a read that misses the overlay and the cache notes the
// generation under the shared lock, reads the backend with no lock held,
// and inserts the result into the cache under the exclusive lock only if
// the generation is unchanged and the key is in neither the overlay nor the
// cache; otherwise it drops the result and starts again. Store.Discard, the
// fold at the end of Store.Persist and the rewind (PrepareRewind discards,
// CommitRewind folds) move the generation, so no value read before them
// enters the cache after them; the overlay arm keeps the invariant the fold
// relies on - a key is never in the overlay and the cache at once.
//
// Persist and CommitRewind (stage 3F Task 2) write the changed NV keys, the
// buffered NT nodes, the native section of the undo record and the native
// root in EM in the store's one batch; after a successful write the overlay
// is FOLDED into the read cache (the values it held are the backend's now)
// and the generation moves.
//
// THE INDEX: per overlay entry one key in a sorted index (a treap over the
// map keys), so Scan finds the overlay records of a range in O(log n + the
// records it walks) instead of walking the whole overlay map. The index
// holds exactly the keys of entries: an entry is created only by
// newEntryLocked and removed only by clear (Discard, PrepareRewind) and the
// fold (Persist, CommitRewind), which reset both together.

import (
	"bytes"
	"container/list"
	cryptorand "crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"github.com/qwid-org/qwid-node/internal/lockrank"
	"sync"
	"sync/atomic"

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

	mu         lockrank.RWMutex
	broken     error  // the store's ErrStoreBroken error, once it broke
	generation uint64 // moved by Discard, the persist fold and the rewind
	// version moves with every change of the overlay (a write, clear, the
	// fold): rootHash and the persist fold refuse when it moved under them.
	version uint64
	// rewindPending: a rewind is prepared (Store.PrepareRewind); Put and
	// Delete are refused until CommitRewind or Discard.
	rewindPending bool
	// entries is the overlay by mapKey(type, key); index holds its keys,
	// sorted.
	entries map[string]*nativeEntry
	index   nativeIndex
	// stale holds the committed keys whose cur may differ from tree.
	stale map[string]struct{}
	// baseRoot is the tree root the backend holds; root the root with every
	// committed entry at its tree value.
	baseRoot, root Ref
	nodes          map[string]nodeEntry // buffered NT nodes by NodeKeySuffix (writer only)
	// nodeCount is len(nodes) as of the last change made under mu: Stats
	// reads it while UpdateTree may be filling nodes with no lock held.
	nodeCount int
	// hashing: a NativeRoot is computing (one writer at a time); a
	// second one is refused as a second writer.
	hashing atomic.Bool

	// The read cache: cache is read under mu (shared) and changed under mu
	// (exclusive); the recency list is also moved by readers, under lruMu.
	cacheSize int
	cache     map[string]*list.Element
	lruMu     sync.Mutex
	lru       *list.List // of *nativeCacheItem, most recent first
}

func newNativeSpace(b Backend) *NativeSpace {
	n := &NativeSpace{mu: lockrank.NewRWMutex(lockrank.Native), b: b, cacheSize: nativeCacheDefaultRecords}
	n.clear()
	return n
}

// Native returns the native key space of the store.
func (s *Store) Native() *NativeSpace { return s.native }

// committedType reports whether records of typ are leaves of the native
// tree.
func committedType(typ byte) bool { return typ != 0 && typ < NativeLocalTypeMin }

// The error classes of the native space (stage 3F review P2). Every error
// of Get, Scan, Put, Delete and NativeRoot wraps exactly one of
//
//   - ErrNativeCallerBug: the call itself is wrong (type 0x00, an empty
//     value, a key over 65,535 bytes, a write while a rewind is prepared, a
//     second writer beside NativeRoot) - nothing was read or changed; an
//     adapter panics on it, as on any caller bug;
//   - ErrNativeReadFault: the backend could not be read, or holds what no
//     persist point writes (an empty value, a listed key outside the asked
//     range, a damaged tree node) - a local storage fault, the overlay is
//     unchanged;
//   - ErrStoreBroken: a write of the store failed earlier; every call
//     returns it until the store is reopened - a storage fault too.
var (
	ErrNativeCallerBug = errors.New("native store: caller bug")
	ErrNativeReadFault = errors.New("native store: read fault")
)

func checkNativeType(typ byte) error {
	if typ == 0 {
		return fmt.Errorf("%w: type 0x00 is not a record type", ErrNativeCallerBug)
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
	n.index = nativeIndex{}
	n.stale = map[string]struct{}{}
	n.nodes = map[string]nodeEntry{}
	n.nodeCount = 0
	n.root = n.baseRoot
	n.cache = map[string]*list.Element{}
	n.lru = list.New()
	n.rewindPending = false
	n.generation++
	n.version++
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
// longer be the space's (Discard, a persist point, a rewind). It never
// moves on Put or Delete.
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
		return nil, fmt.Errorf("%w: reading %x: %w", ErrNativeReadFault, key, err)
	}
	if !found {
		return nil, nil
	}
	if len(v) == 0 {
		return nil, fmt.Errorf("%w: key %x holds an empty value", ErrNativeReadFault, key)
	}
	return v, nil
}

// ChangedRecords returns copied overlay changes in (type,key) order. Each
// key includes the type byte. A nil value denotes deletion.
func (n *NativeSpace) ChangedRecords() ([]KV, error) {
	n.mu.RLock()
	defer n.mu.RUnlock()
	if n.broken != nil {
		return nil, n.broken
	}
	var changes []KV
	n.index.ascend("", true, func(k string) bool {
		e := n.entries[k]
		if !equalValue(e.cur, e.base) {
			changes = append(changes, KV{Key: []byte(k), Value: copyValue(e.cur)})
		}
		return true
	})
	return changes, nil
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
// absent. The value is the caller's copy. Errors: ErrNativeCallerBug (type
// 0x00), ErrNativeReadFault (a failed backend read, a stored value that is
// empty), ErrStoreBroken.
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
//
// Cost: per backend page (at most nativeScanPage keys) one search of the
// overlay index and the overlay records up to the page's last key, so
// O(log n + the records walked), whatever the overlay's size.
//
// Scan is NOT a snapshot beside a writer: each backend page and each
// overlay range is read at its own moment, so a scan running beside the
// writer role may see some of its writes and not others (the per-record
// freshness of Get). A type that holds the EMPTY key must not be paged by
// passing the last key returned as after: the empty key as after means
// "from the first key", and the scan would start again.
//
// Errors: ErrNativeCallerBug (type 0x00), ErrNativeReadFault (a failed
// listing or read, a stored value that is empty, a listed key outside the
// range), ErrStoreBroken.
func (n *NativeSpace) Scan(typ byte, prefix, after []byte, limit int) (keys, values [][]byte, err error) {
	if err := checkNativeType(typ); err != nil {
		return nil, nil, err
	}
	if limit <= 0 {
		return nil, nil, nil
	}
	n.mu.RLock()
	broken := n.broken
	n.mu.RUnlock()
	if broken != nil {
		return nil, nil, broken
	}
	rangePrefix := mapKey(typ, prefix)
	// The overlay is read from ovFrom (inclusive when ovIncl).
	ovFrom, ovIncl := rangePrefix, true
	if len(after) > 0 && bytes.Compare(after, prefix) >= 0 {
		ovFrom, ovIncl = mapKey(typ, after), false
	}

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
			return nil, nil, fmt.Errorf("%w: listing %x: %w", ErrNativeReadFault, full, err)
		}
		exhausted := len(listed) < page
		bk := make([][]byte, len(listed))
		for i, k := range listed {
			if len(k) < len(full) || !bytes.Equal(k[:len(full)], full) {
				return nil, nil, fmt.Errorf("%w: listing %x returned key %x", ErrNativeReadFault, full, k)
			}
			bk[i] = k[strip:]
		}
		// The overlay records of this page: from ovFrom up to the page's
		// last key (all of them once the backend is exhausted), stopping
		// once they alone hold the records still wanted - the merge below
		// reaches limit at or before the last of them (truncated).
		var upper []byte
		if !exhausted {
			upper = bk[len(bk)-1]
		}
		ov, truncated, err := n.overlayRange(typ, ovFrom, ovIncl, rangePrefix, upper, !exhausted, limit-len(keys))
		if err != nil {
			return nil, nil, err
		}
		if len(ov) > 0 {
			ovFrom, ovIncl = mapKey(typ, ov[len(ov)-1].key), false
		}
		if !exhausted && !truncated {
			ovFrom, ovIncl = mapKey(typ, upper), false
		}
		oi, bi := 0, 0
		for len(keys) < limit {
			ovOK := oi < len(ov)
			bOK := bi < len(bk) && !(truncated && len(ov) > 0 && bytes.Compare(bk[bi], ov[len(ov)-1].key) > 0)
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
		// A truncated page fills the scan: overlayRange stopped after the
		// `want` live records still missing, and the merge emits every one
		// of them (backend keys beyond the last are left out), so the loop
		// above ended at len(keys) == limit.
		if exhausted {
			break
		}
		cursor, hasCursor = upper, true
	}
	return keys, values, nil
}

// scanRec is one overlay record of a Scan page.
type scanRec struct {
	key []byte // without the type byte
	cur []byte // nil: deleted
}

// overlayRange returns the overlay records of type typ under rangePrefix
// from `from` (inclusive when incl) up to upper (relative key, inclusive)
// when bounded, in ascending order, copies; it stops after `want` live
// (non-deleted) records and then reports truncated. Under n.mu (shared).
func (n *NativeSpace) overlayRange(typ byte, from string, incl bool, rangePrefix string, upper []byte, bounded bool, want int) ([]scanRec, bool, error) {
	n.mu.RLock()
	defer n.mu.RUnlock()
	if n.broken != nil {
		return nil, false, n.broken
	}
	var out []scanRec
	live, truncated := 0, false
	n.index.ascend(from, incl, func(k string) bool {
		if len(k) < len(rangePrefix) || k[:len(rangePrefix)] != rangePrefix {
			return false
		}
		rel := []byte(k[1:])
		if bounded && bytes.Compare(rel, upper) > 0 {
			return false
		}
		e := n.entries[k]
		out = append(out, scanRec{key: rel, cur: copyValue(e.cur)})
		if e.cur != nil {
			live++
			if live == want {
				truncated = true
				return false
			}
		}
		return true
	})
	return out, truncated, nil
}

// ---- writes (overlay only; writer role) ----

// Put sets record (typ, key) to value. Errors: ErrNativeCallerBug (type
// 0x00, an empty value, a key over 65,535 bytes, a prepared rewind
// pending), ErrNativeReadFault (the record's backend value - read when it is
// in neither the overlay nor the read cache - could not be read or is
// empty), ErrStoreBroken. Nothing changes on an error.
func (n *NativeSpace) Put(typ byte, key, value []byte) error {
	if err := checkNativeType(typ); err != nil {
		return err
	}
	if len(value) == 0 {
		return fmt.Errorf("%w: an empty value for type %#x key %x (a record is never empty; Delete removes it)", ErrNativeCallerBug, typ, key)
	}
	if err := checkNativeKey(typ, key); err != nil {
		return err
	}
	return n.write(mapKey(typ, key), append([]byte{}, value...), false)
}

// Delete removes record (typ, key); deleting an absent record is no error.
// Errors: as Put (no empty-value refusal).
func (n *NativeSpace) Delete(typ byte, key []byte) error {
	if err := checkNativeType(typ); err != nil {
		return err
	}
	if err := checkNativeKey(typ, key); err != nil {
		return err
	}
	return n.write(mapKey(typ, key), nil, false)
}

// checkNativeKey refuses a key the undo record cannot hold (its length is
// a u16 there).
func checkNativeKey(typ byte, key []byte) error {
	if len(key) > maxNativeKeyBytes {
		return fmt.Errorf("%w: a key of %d bytes for type %#x (at most %d)", ErrNativeCallerBug, len(key), typ, maxNativeKeyBytes)
	}
	return nil
}

// maxNativeKeyBytes bounds a record key: the undo record stores its length
// as a u16.
const maxNativeKeyBytes = 0xFFFF

// errNativeRewindPending: Put or Delete while a rewind is prepared.
var errNativeRewindPending = fmt.Errorf("%w: a prepared rewind is pending (CommitRewind or Discard first)", ErrNativeCallerBug)

// write sets the current value of k (nil: absent), creating its overlay
// entry from the cache or the backend. A prepared rewind refuses it unless
// restoring (the rewind itself writing the old values).
func (n *NativeSpace) write(k string, v []byte, restoring bool) error {
	for {
		n.mu.Lock()
		if n.broken != nil {
			err := n.broken
			n.mu.Unlock()
			return err
		}
		if n.rewindPending && !restoring {
			n.mu.Unlock()
			return errNativeRewindPending
		}
		if e, ok := n.entries[k]; ok {
			e.cur = v
			n.version++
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
	n.index.insert(k)
	n.version++
	n.markStaleLocked(k)
}

// markStaleLocked notes that the tree may be behind k. Under n.mu
// (exclusive).
func (n *NativeSpace) markStaleLocked(k string) {
	if committedType(k[0]) {
		n.stale[k] = struct{}{}
	}
}

// ---- the overlay index ----

// nativeIndex is a treap over the overlay's map keys: insert and an
// ascending walk from a bound, O(log n) expected each (plus the keys
// walked). Priorities come from a xorshift sequence seeded from
// crypto/rand for every fresh index (each Discard, persist point and
// rewind starts one): whoever chooses the insertion order - a block
// producer choosing which records a block touches - cannot choose the
// shape and make the index a path. The shape has no consensus role: it
// decides only the cost of Scan, never a result, a root or a stored byte.
// The zero value is an empty index. Under n.mu.
type nativeIndex struct {
	root *nativeIndexNode
	n    int
	rnd  uint64
}

type nativeIndexNode struct {
	key         string
	pri         uint64
	left, right *nativeIndexNode
}

// len is the number of keys.
func (x *nativeIndex) len() int { return x.n }

// insert adds k (absent from the index).
func (x *nativeIndex) insert(k string) {
	if x.rnd == 0 {
		x.rnd = indexSeed()
	}
	x.rnd ^= x.rnd << 13
	x.rnd ^= x.rnd >> 7
	x.rnd ^= x.rnd << 17
	x.root = indexInsert(x.root, k, x.rnd)
	x.n++
}

func indexInsert(t *nativeIndexNode, k string, pri uint64) *nativeIndexNode {
	if t == nil {
		return &nativeIndexNode{key: k, pri: pri}
	}
	if k < t.key {
		t.left = indexInsert(t.left, k, pri)
		if t.left.pri > t.pri { // rotate right
			l := t.left
			t.left, l.right = l.right, t
			return l
		}
	} else {
		t.right = indexInsert(t.right, k, pri)
		if t.right.pri > t.pri { // rotate left
			r := t.right
			t.right, r.left = r.left, t
			return r
		}
	}
	return t
}

// ascend calls fn with every key at or after from (strictly after when
// !incl), ascending, until fn returns false.
func (x *nativeIndex) ascend(from string, incl bool, fn func(k string) bool) {
	var stack []*nativeIndexNode
	for t := x.root; t != nil; {
		if t.key > from || (incl && t.key == from) {
			stack = append(stack, t)
			t = t.left
		} else {
			t = t.right
		}
	}
	for len(stack) > 0 {
		t := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if !fn(t.key) {
			return
		}
		for c := t.right; c != nil; c = c.left {
			stack = append(stack, c)
		}
	}
}

// indexSeed is a non-zero xorshift state from crypto/rand (a fixed odd
// constant should crypto/rand fail, which costs only the shape's
// unpredictability).
func indexSeed() uint64 {
	var b [8]byte
	if _, err := cryptorand.Read(b[:]); err == nil {
		if v := binary.LittleEndian.Uint64(b[:]); v != 0 {
			return v
		}
	}
	return 0x9E3779B97F4A7C15
}
