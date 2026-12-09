package stateDB

// The native tree (stage 3F design sec. 3.1; consensus): one more instance
// of the compact sparse Merkle tree of smt.go, with its own tags, over the
// COMMITTED native records (types 0x01..0x3F):
//
//	path(type, key)  = H(type || key)
//	V(type, value)   = H(0x08 || type || value)
//	nativeRoot       = Root({(path(t, k), V(t, v)) : committed record (t, k) -> v})
//
// leaf and inner hashes tagged 0x06 / 0x07. Local records (0x40..0xFF)
// never reach the tree. The tree's nodes are stored under NT +
// NodeKeySuffix, buffered in the space's overlay as the EVM trees buffer
// theirs (overlayNodes).

import (
	"errors"
	"fmt"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/blake2b"
)

// NativeTreeTags: the native tree (record path -> V(type, value)). Tags
// 0x00..0x05 are the EVM trees' and hashes'.
var NativeTreeTags = TreeTags{0x06, 0x07}

// NativeRecordTag prefixes the leaf value of a native record.
const NativeRecordTag byte = 0x08

// NativePath is the tree position of record (typ, key): H(typ || key).
func NativePath(typ byte, key []byte) common.Hash {
	b := make([]byte, 0, 1+len(key))
	b = append(b, typ)
	return PathOf(append(b, key...))
}

// NativeLeafValue is the leaf value of a record of type typ holding value:
// H(0x08 || typ || value). It is never the 32 zero bytes that mean
// "delete" (a hash output).
func NativeLeafValue(typ byte, value []byte) common.Hash {
	b := make([]byte, 0, 2+len(value))
	b = append(b, NativeRecordTag, typ)
	return common.Hash(blake2b.Sum256(append(b, value...)))
}

// nativeNodeKey is the backend key of the native-tree node with suffix
// NodeKeySuffix(depth, path).
func nativeNodeKey(suffix string) []byte {
	return prefixed(common.NativeNodeDBPrefix, []byte(suffix))
}

// NativeRoot is the root of the native tree over the current native state:
// one UpdateTree over the committed records whose current value differs
// from the value the tree holds. Cached: with nothing written since the
// last call it costs nothing, and a record written back to the value the
// tree holds costs no hash. Writer role only (design sec. 12.1: under
// common.BlockMutex). An error leaves the space usable: the node buffer is
// dropped and the tree returns to the backend's, to be recomputed on the
// next call. A write, Discard, persist, rewind or second NativeRoot running
// beside it (a second writer, a caller bug) makes it return an error
// instead of a root. Errors: ErrNativeCallerBug (a second writer),
// ErrNativeReadFault (a node could not be read or is damaged),
// ErrStoreBroken.
func (s *Store) NativeRoot() (common.Hash, error) {
	if s.native == nil {
		return common.Hash{}, errors.New("native store: the store has no native space")
	}
	return s.native.rootHash()
}

func (n *NativeSpace) rootHash() (common.Hash, error) {
	n.mu.RLock()
	if n.broken != nil {
		err := n.broken
		n.mu.RUnlock()
		return common.Hash{}, err
	}
	if !n.hashing.CompareAndSwap(false, true) {
		// Two hashing calls would fill the node buffer together.
		n.mu.RUnlock()
		return common.Hash{}, fmt.Errorf("%w: native tree: a NativeRoot is already computing (a second writer)", ErrNativeCallerBug)
	}
	defer n.hashing.Store(false)
	gen, version := n.generation, n.version

	type recordChange struct {
		key   string
		value []byte
	}
	var records []recordChange
	for k := range n.stale {
		e := n.entries[k]
		if !equalValue(e.cur, e.tree) {
			// A write replaces cur. Its backing bytes remain immutable.
			records = append(records, recordChange{k, e.cur})
		}
	}
	root := n.root
	ns := overlayNodes{b: n.b, nodes: n.nodes, key: nativeNodeKey, space: "native store"}
	n.mu.RUnlock()

	changes := make([]Change, len(records))
	for i, r := range records {
		changes[i].Path = NativePath(r.key[0], []byte(r.key[1:]))
		if r.value != nil {
			changes[i].Value = NativeLeafValue(r.key[0], r.value)
		}
	}

	ref, err := UpdateTree(NativeTreeTags, ns, root, changes)

	n.mu.Lock()
	defer n.mu.Unlock()
	n.nodeCount = len(n.nodes)
	switch {
	case n.generation != gen:
		// Discarded, persisted or rewound while hashing: the space is
		// another one now (its node buffer and tree were reset with it);
		// this result belongs to none.
		return common.Hash{}, fmt.Errorf("%w: native tree: the space was discarded, persisted or rewound while its root was computed (a second writer)", ErrNativeCallerBug)
	case n.version != version:
		// Written while hashing: the hashed values may be stale and the
		// node buffer holds nodes of a tree no record describes.
		n.resetTree()
		return common.Hash{}, fmt.Errorf("%w: native tree: the space was written while its root was computed (a second writer)", ErrNativeCallerBug)
	case err != nil:
		n.resetTree()
		if errors.Is(err, ErrStoreBroken) {
			return common.Hash{}, err
		}
		return common.Hash{}, fmt.Errorf("%w: native tree: %w", ErrNativeReadFault, err)
	}
	n.root = ref
	for _, record := range records {
		e := n.entries[record.key]
		e.tree = e.cur
	}
	n.stale = map[string]struct{}{}
	return ref.RootHash(), nil
}

// resetTree drops the node buffer and returns the tree to the backend's
// state; every committed overlay entry becomes stale. Under n.mu
// (exclusive).
func (n *NativeSpace) resetTree() {
	n.nodes = map[string]nodeEntry{}
	n.nodeCount = 0
	n.root = n.baseRoot
	n.stale = map[string]struct{}{}
	for k, e := range n.entries {
		e.tree = e.base
		if committedType(k[0]) {
			n.stale[k] = struct{}{}
		}
	}
}
