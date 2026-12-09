package stateDB

// The native side of a persist point and a rewind (stage 3F design sec.
// 1.3, 1.4, 11.1): the native section of the undo record, the native keys
// of the persist batch, the undo into the overlay, and the fold of the
// overlay into the read cache after a successful write.
//
// The native section follows the 2D body of EVERY undo record (also when
// nothing changed). VALUES ONLY: no tree node; NT, EM and the roots follow
// from the values. Node-local encoding, integers little-endian:
//
//	native = prevNativeRoot(32)
//	         || u32(nNative) || nNative x ( type(1) || u16(len(key)) || key
//	                                        || 0                         (was absent)
//	                                        |  1 || u32(len(old)) || old ) (old value, not empty)
//
// one item per record of either class (committed or local) whose value
// differs from the backend's, strictly ascending by (type, key).

import (
	"errors"
	"fmt"
	"sort"

	"github.com/qwid-org/qwid-node/common"
)

// nativeUndo is one item of the native section: the record (typ, key) and
// its value before the persist point (nil: absent).
type nativeUndo struct {
	typ byte
	key []byte
	old []byte
}

// nativeItemMinBytes is the smallest encoded item: type, key length, flag.
const nativeItemMinBytes = 1 + 2 + 1

func appendU16(b []byte, v uint16) []byte { return append(b, byte(v), byte(v>>8)) }

// appendNativeSection appends the native section of an undo record.
func appendNativeSection(b []byte, prevRoot common.Hash, items []nativeUndo) []byte {
	b = append(b, prevRoot[:]...)
	b = appendU32(b, uint32(len(items)))
	for _, it := range items {
		b = append(b, it.typ)
		b = appendU16(b, uint16(len(it.key)))
		b = append(b, it.key...)
		if it.old == nil {
			b = append(b, 0)
			continue
		}
		b = append(b, 1)
		b = appendU32(b, uint32(len(it.old)))
		b = append(b, it.old...)
	}
	return b
}

func (d *decoder) u16() uint16 {
	v := d.take(2)
	if v == nil {
		return 0
	}
	return uint16(v[0]) | uint16(v[1])<<8
}

// nativeSection decodes the native section strictly: type 0x00, an empty
// old value, an unknown flag, items out of (type, key) order or repeated
// are errors.
func (d *decoder) nativeSection() (common.Hash, []nativeUndo) {
	root := d.hash()
	c := d.u32()
	if d.err == nil && uint64(c)*nativeItemMinBytes > uint64(len(d.b)) {
		d.err = fmt.Errorf("native section: %d items cannot fit in %d bytes", c, len(d.b))
		return common.Hash{}, nil
	}
	var items []nativeUndo
	for i := 0; i < int(c) && d.err == nil; i++ {
		it := nativeUndo{typ: d.byte1()}
		it.key = append([]byte{}, d.take(int(d.u16()))...)
		switch d.byte1() {
		case 0:
		case 1:
			n := d.u32()
			if d.err == nil && uint64(n) > uint64(len(d.b)) {
				d.err = fmt.Errorf("native section: old value of %d bytes, have %d", n, len(d.b))
				break
			}
			it.old = append([]byte{}, d.take(int(n))...)
			if d.err == nil && len(it.old) == 0 {
				d.err = errors.New("native section: an empty old value")
			}
		default:
			if d.err == nil {
				d.err = errors.New("native section: bad item kind")
			}
		}
		if d.err == nil && it.typ == 0 {
			d.err = errors.New("native section: type 0x00")
		}
		if i > 0 && d.err == nil {
			p := items[i-1]
			if mapKey(p.typ, p.key) >= mapKey(it.typ, it.key) {
				d.err = errors.New("native section: items not strictly ascending by (type, key)")
			}
		}
		items = append(items, it)
	}
	return root, items
}

// nativeDelta is the native part of a persist or rewind batch.
type nativeDelta struct {
	puts    []KV
	deletes [][]byte
	undo    []nativeUndo // the old values, ascending by (type, key)
	root    Ref          // the native tree's root reference after the batch
	version uint64       // the space's version the delta was taken at
}

// collectChanges lists the overlay's changes against the backend in a
// fixed order: the NV keys of the records whose value differs from the
// backend's (a clean entry writes no key and no undo item), then the
// buffered NT nodes, by suffix. rootHash must have run: the tree is
// current. Writer role.
func (n *NativeSpace) collectChanges() (nativeDelta, error) {
	n.mu.RLock()
	defer n.mu.RUnlock()
	if n.broken != nil {
		return nativeDelta{}, n.broken
	}
	if len(n.stale) != 0 {
		for k := range n.stale {
			if e := n.entries[k]; !equalValue(e.cur, e.tree) {
				return nativeDelta{}, errors.New("native store: the native tree is behind the overlay (NativeRoot first)")
			}
		}
	}
	var d nativeDelta
	keys := make([]string, 0, len(n.entries))
	for k, e := range n.entries {
		if !equalValue(e.cur, e.base) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		e := n.entries[k]
		if e.cur == nil {
			d.deletes = append(d.deletes, valueKey(k))
		} else {
			d.puts = append(d.puts, KV{Key: valueKey(k), Value: copyValue(e.cur)})
		}
		d.undo = append(d.undo, nativeUndo{typ: k[0], key: []byte(k[1:]), old: copyValue(e.base)})
	}
	for _, suffix := range sortedNodeKeys(n.nodes) {
		nd := n.nodes[suffix]
		if nd.deleted {
			d.deletes = append(d.deletes, nativeNodeKey(suffix))
		} else {
			d.puts = append(d.puts, KV{Key: nativeNodeKey(suffix), Value: encodeNode(nd.left, nd.right)})
		}
	}
	d.root = n.root
	d.version = n.version
	return d, nil
}

// restore writes the old values of one undo record into the overlay (the
// rewind; records come newest first, so the OLDEST value is written last
// and wins).
func (n *NativeSpace) restore(items []nativeUndo) error {
	for _, it := range items {
		if err := n.write(mapKey(it.typ, it.key), copyValue(it.old), true); err != nil {
			return err
		}
	}
	return nil
}

// setRewindPending marks a prepared rewind: Put and Delete refuse until
// the fold (CommitRewind) or clear (Discard).
func (n *NativeSpace) setRewindPending() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.rewindPending = true
}

// fold runs after the batch holding d was written: the overlay's values
// are the backend's now. Under n.mu (exclusive) it moves every overlay
// value into the read cache (the overlay shadowed the cache, so none of
// its keys is cached), drops the overlay, its index and node buffer, takes
// root as the backend's tree, ends a prepared rewind and moves the
// generation. An overlay written since d was taken (a second writer) is an
// error: the write is done and memory no longer knows the stored state.
func (n *NativeSpace) fold(d nativeDelta) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.version != d.version {
		return errors.New("native store: the native space was written during the persist or rewind (a second writer)")
	}
	for k, e := range n.entries {
		n.cacheInsert(k, e.cur)
	}
	n.entries = map[string]*nativeEntry{}
	n.index = nativeIndex{}
	n.stale = map[string]struct{}{}
	n.nodes = map[string]nodeEntry{}
	n.nodeCount = 0
	n.baseRoot, n.root = d.root, d.root
	n.rewindPending = false
	n.generation++
	n.version++
	return nil
}

// counts is the native part of StoreStats.
func (n *NativeSpace) counts() (entries, dirty, nodes, cached int) {
	n.mu.RLock()
	defer n.mu.RUnlock()
	for _, e := range n.entries {
		if !equalValue(e.cur, e.base) {
			dirty++
		}
	}
	return len(n.entries), dirty, n.nodeCount, len(n.cache)
}

// NativeChange is one record changed since the last persist point: Old is
// its value there, New its current value (nil: absent).
type NativeChange struct {
	Type          byte
	Key, Old, New []byte
}

// Changes lists the records whose current value differs from the value of
// the last persist point (a record written back to that value is not
// listed), sorted by (type, key), the caller's copies - for the state dump.
// It reads under the shared lock and changes nothing: neither the overlay,
// its index, the stale set nor the tree. On a broken store it lists what
// memory holds.
func (n *NativeSpace) Changes() []NativeChange {
	n.mu.RLock()
	defer n.mu.RUnlock()
	keys := make([]string, 0, len(n.entries))
	for k, e := range n.entries {
		if !equalValue(e.cur, e.base) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	out := make([]NativeChange, 0, len(keys))
	for _, k := range keys {
		e := n.entries[k]
		out = append(out, NativeChange{Type: k[0], Key: []byte(k[1:]), Old: copyValue(e.base), New: copyValue(e.cur)})
	}
	return out
}
