package stateDB

// Compact sparse Merkle tree (stage 2D design sec. 1 and 2; consensus).
//
// A tree commits to a set S of pairs (path, V), path and V 32 bytes, paths
// distinct, V never zero (zero = delete). H is unkeyed Blake2b-256.
//
//	path        = H(key)            no tag: a path is a position, never a node hash
//	bit i       = (path[i/8] >> (7 - i%8)) & 1, 0 goes left
//	EMPTY       = 32 zero bytes
//	leaf(p, V)  = H(tagL || p || V)
//	inner(l, r) = H(tagI || l || r)
//	Root(S, d)  = EMPTY if S is empty; leaf(p, V) if S = {(p, V)}, whatever d;
//	              otherwise inner(Root(S0, d+1), Root(S1, d+1)), S0/S1 the
//	              elements with bit d = 0/1.
//
// A single-leaf subtree collapses to its leaf at any depth; a chain of inner
// nodes with one EMPTY child is NOT skipped. The tree root is Root(S, 0).
//
// This file holds the hashing and the incremental update over an abstract
// node store; smt_reference.go computes Root(S, d) literally, and the two are
// checked against each other and against testdata/smt_vectors.json.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"sync/atomic"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/blake2b"
)

// TreeTags are the domain bytes of one tree instance: Leaf prefixes a leaf
// hash, Inner an inner-node hash.
type TreeTags struct{ Leaf, Inner byte }

var (
	// StorageTreeTags: the storage tree of one contract (slot key -> value).
	StorageTreeTags = TreeTags{0x00, 0x01}
	// ContractTreeTags: the contract tree (address -> record hash).
	ContractTreeTags = TreeTags{0x02, 0x03}
)

const (
	// RecordHashTag prefixes a contract record hash.
	RecordHashTag byte = 0x04
	// TokenHashTag prefixes a registered token's hash.
	TokenHashTag byte = 0x05
)

// EmptyRoot is the root of an empty tree: 32 zero bytes.
var EmptyRoot common.Hash

// treePathBits is the length of a path in bits, and so the bound on the
// depth of every node: an inner node splits two distinct paths, which differ
// at some bit below 256, so inner nodes sit at depths 0..255.
const treePathBits = 256

var treeHashCount atomic.Uint64

// TreeHashCount is the number of LeafHash and InnerHash calls since the last
// ResetTreeHashCount (process-wide; for cost tests and benchmarks).
func TreeHashCount() uint64 { return treeHashCount.Load() }

// ResetTreeHashCount sets TreeHashCount to 0.
func ResetTreeHashCount() { treeHashCount.Store(0) }

// PathOf is the tree position of key: H(key), no tag.
func PathOf(key []byte) common.Hash {
	return common.Hash(blake2b.Sum256(key))
}

// PathBit is bit i of path, most significant bit of byte 0 first. Valid
// for i in 0..255 only; any other i panics (index out of range) or reads
// the wrong bit.
func PathBit(path common.Hash, i int) byte {
	return (path[i/8] >> (7 - uint(i%8))) & 1
}

// LeafHash is H(t.Leaf || path || value). It does not depend on the depth
// at which the leaf sits.
func LeafHash(t TreeTags, path, value common.Hash) common.Hash {
	treeHashCount.Add(1)
	var buf [1 + 2*common.HashLength]byte
	buf[0] = t.Leaf
	copy(buf[1:], path[:])
	copy(buf[1+common.HashLength:], value[:])
	return common.Hash(blake2b.Sum256(buf[:]))
}

// InnerHash is H(t.Inner || l || r).
func InnerHash(t TreeTags, l, r common.Hash) common.Hash {
	treeHashCount.Add(1)
	var buf [1 + 2*common.HashLength]byte
	buf[0] = t.Inner
	copy(buf[1:], l[:])
	copy(buf[1+common.HashLength:], r[:])
	return common.Hash(blake2b.Sum256(buf[:]))
}

func appendU64(b []byte, v uint64) []byte {
	return binary.LittleEndian.AppendUint64(b, v)
}

func appendBytes(b, v []byte) []byte {
	return append(appendU64(b, uint64(len(v))), v...)
}

// TokenHash is H(0x05 || u64(regHeight) || u64(decimals) || bytes(name) ||
// bytes(symbol)), u64 8 bytes little-endian, bytes(b) = u64(len(b)) || b.
// An address that is not a registered token has token hash EmptyRoot (32 zero
// bytes); the caller uses that instead of calling TokenHash.
func TokenHash(regHeight int64, decimals uint8, name, symbol []byte) common.Hash {
	b := make([]byte, 0, 1+4*8+len(name)+len(symbol))
	b = append(b, TokenHashTag)
	b = appendU64(b, uint64(regHeight))
	b = appendU64(b, uint64(decimals))
	b = appendBytes(b, name)
	b = appendBytes(b, symbol)
	return common.Hash(blake2b.Sum256(b))
}

// RecordHash is H(0x04 || u64(nonce) || codeHash || storageRoot || tokenHash),
// the contract-tree value of an address whose record is non-default.
func RecordHash(nonce uint64, codeHash, storageRoot, tokenHash common.Hash) common.Hash {
	var buf [1 + 8 + 3*common.HashLength]byte
	buf[0] = RecordHashTag
	binary.LittleEndian.PutUint64(buf[1:9], nonce)
	copy(buf[9:], codeHash[:])
	copy(buf[9+common.HashLength:], storageRoot[:])
	copy(buf[9+2*common.HashLength:], tokenHash[:])
	return common.Hash(blake2b.Sum256(buf[:]))
}

// RefKind says what a child reference points at.
type RefKind byte

const (
	RefEmpty RefKind = 0
	RefLeaf  RefKind = 1
	RefInner RefKind = 2
)

// Ref is a reference to a subtree: empty, a single leaf (its path and leaf
// hash) or an inner node (its hash; the node itself is in the NodeStore at
// the reference's depth and path prefix). Path is set for a leaf only.
type Ref struct {
	Kind RefKind
	Path common.Hash
	Hash common.Hash
}

// RootHash is the hash the reference contributes to its parent: EmptyRoot
// for RefEmpty, the leaf or inner hash otherwise.
func (r Ref) RootHash() common.Hash {
	if r.Kind == RefEmpty {
		return EmptyRoot
	}
	return r.Hash
}

// Encode is the node-local encoding of r: the kind byte, then for a leaf its
// path and hash, for an inner node its hash, for an empty reference nothing.
func (r Ref) Encode() []byte {
	switch r.Kind {
	case RefLeaf:
		b := make([]byte, 0, 1+2*common.HashLength)
		b = append(b, byte(RefLeaf))
		b = append(b, r.Path[:]...)
		return append(b, r.Hash[:]...)
	case RefInner:
		b := make([]byte, 0, 1+common.HashLength)
		b = append(b, byte(RefInner))
		return append(b, r.Hash[:]...)
	default:
		return []byte{byte(RefEmpty)}
	}
}

// DecodeRef decodes one reference from the start of b and returns it with
// the number of bytes it took.
func DecodeRef(b []byte) (Ref, int, error) {
	if len(b) == 0 {
		return Ref{}, 0, errors.New("smt: empty reference encoding")
	}
	switch RefKind(b[0]) {
	case RefEmpty:
		return Ref{}, 1, nil
	case RefLeaf:
		if len(b) < 1+2*common.HashLength {
			return Ref{}, 0, fmt.Errorf("smt: leaf reference needs %d bytes, have %d", 1+2*common.HashLength, len(b))
		}
		var r Ref
		r.Kind = RefLeaf
		copy(r.Path[:], b[1:1+common.HashLength])
		copy(r.Hash[:], b[1+common.HashLength:1+2*common.HashLength])
		return r, 1 + 2*common.HashLength, nil
	case RefInner:
		if len(b) < 1+common.HashLength {
			return Ref{}, 0, fmt.Errorf("smt: inner reference needs %d bytes, have %d", 1+common.HashLength, len(b))
		}
		var r Ref
		r.Kind = RefInner
		copy(r.Hash[:], b[1:1+common.HashLength])
		return r, 1 + common.HashLength, nil
	default:
		return Ref{}, 0, fmt.Errorf("smt: unknown reference kind %d", b[0])
	}
}

// NodeStore holds the inner nodes of one tree. A node is identified by its
// depth and the first depth bits of path (the remaining bits are ignored).
// PutNode and DeleteNode cannot fail here: a store that buffers writes
// reports failure when it commits them.
//
// Contract for a store that buffers writes over a database:
//   - read-your-writes: GetNode sees every PutNode and DeleteNode made
//     through the store since its last commit, across successive UpdateTree
//     calls, before anything is committed;
//   - a buffered DeleteNode shadows the database: GetNode answers found =
//     false for that node until a later PutNode, whatever the database holds;
//   - when UpdateTree returns an error, the caller drops the WHOLE node
//     buffer of that tree since its last commit (the failed call may have
//     written part of its nodes), not only the returned root.
type NodeStore interface {
	GetNode(depth uint16, path common.Hash) (left, right Ref, found bool, err error)
	PutNode(depth uint16, path common.Hash, left, right Ref)
	DeleteNode(depth uint16, path common.Hash)
}

// NodeKeySuffix is the store key of the node at (depth, path): depth as 2
// bytes big-endian, then the first ceil(depth/8) bytes of path with the bits
// past depth cleared. Valid for depth 0..256 (inner nodes use 0..255); a
// larger depth is clamped to the 32 path bytes and names no node.
func NodeKeySuffix(depth uint16, path common.Hash) []byte {
	n := (int(depth) + 7) / 8
	if n > common.HashLength {
		n = common.HashLength
	}
	b := make([]byte, 2+n)
	binary.BigEndian.PutUint16(b, depth)
	copy(b[2:], path[:n])
	if rem := int(depth) % 8; rem != 0 && n > 0 {
		b[1+n] &= byte(0xFF) << (8 - uint(rem))
	}
	return b
}

// Change sets Path to Value, or removes Path when Delete is set or Value is
// zero (zero = delete).
type Change struct {
	Path, Value common.Hash
	Delete      bool
}

func (c Change) removes() bool { return c.Delete || c.Value == EmptyRoot }

// UpdateTree applies changes to the tree whose root reference is root and
// returns the new root reference. The result is independent of the order of
// changes; two changes naming one path are an error. A change equal to what
// the tree holds writes nothing, a delete of an absent path is a no-op.
// Nodes are read only where an existing inner node meets a change; a subtree
// left with one leaf collapses to that leaf's reference and every node below
// it is deleted, so the store holds exactly the nodes reachable from the
// returned root. On error the root is returned unchanged and the store may
// hold partial writes: the caller drops the whole node buffer (NodeStore).
//
// Node content read from the store is trusted except for one structural
// check: a leaf child whose path does not lie under the position walked is
// an error (a corrupted store). Nodes are not re-hashed against their
// parent's reference (that would cost a hash per read); cmd/checkEVMState is
// the detector of corrupted node content.
func UpdateTree(t TreeTags, ns NodeStore, root Ref, changes []Change) (Ref, error) {
	if len(changes) == 0 {
		return root, nil
	}
	sorted := make([]Change, len(changes))
	copy(sorted, changes)
	sort.Slice(sorted, func(i, j int) bool { return pathLess(sorted[i].Path, sorted[j].Path) })
	for i := 1; i < len(sorted); i++ {
		if sorted[i].Path == sorted[i-1].Path {
			return root, fmt.Errorf("smt: two changes for path %x", sorted[i].Path)
		}
	}
	u := treeUpdater{t: t, ns: ns}
	out, err := u.update(0, root, sorted)
	if err != nil {
		return root, err
	}
	return out, nil
}

func pathLess(a, b common.Hash) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// splitChanges returns the index of the first element of s (sorted by path, all
// sharing their first d bits) whose bit d is 1.
func splitChanges(s []Change, d int) int {
	return sort.Search(len(s), func(i int) bool { return PathBit(s[i].Path, d) == 1 })
}

func splitRefs(s []Ref, d int) int {
	return sort.Search(len(s), func(i int) bool { return PathBit(s[i].Path, d) == 1 })
}

type treeUpdater struct {
	t  TreeTags
	ns NodeStore
}

// update returns the reference of the subtree at depth d whose current
// reference is ref, after changes (sorted, distinct, non-empty, all sharing
// their first d bits with the subtree's position).
func (u *treeUpdater) update(d int, ref Ref, changes []Change) (Ref, error) {
	if len(changes) == 0 {
		return ref, nil
	}
	switch ref.Kind {
	case RefEmpty:
		return u.build(d, u.leavesOf(nil, changes))
	case RefLeaf:
		leaves := u.leavesOf(&ref, changes)
		if len(leaves) == 1 && leaves[0] == ref {
			return ref, nil // the changes rewrote the held value or deleted absent paths
		}
		return u.build(d, leaves)
	case RefInner:
		if d >= treePathBits {
			return ref, fmt.Errorf("smt: inner reference at depth %d", d)
		}
		at := changes[0].Path
		left, right, found, err := u.ns.GetNode(uint16(d), at)
		if err != nil {
			return ref, fmt.Errorf("smt: reading node at depth %d: %w", d, err)
		}
		if !found {
			return ref, fmt.Errorf("smt: node at depth %d, path %x missing for inner reference %x", d, at, ref.Hash)
		}
		if err := checkChild(left, at, d, 0); err != nil {
			return ref, err
		}
		if err := checkChild(right, at, d, 1); err != nil {
			return ref, err
		}
		k := splitChanges(changes, d)
		newLeft, err := u.update(d+1, left, changes[:k])
		if err != nil {
			return ref, err
		}
		newRight, err := u.update(d+1, right, changes[k:])
		if err != nil {
			return ref, err
		}
		if newLeft == left && newRight == right {
			return ref, nil
		}
		return u.join(d, at, newLeft, newRight), nil
	default:
		return ref, fmt.Errorf("smt: unknown reference kind %d", ref.Kind)
	}
}

// checkChild is the structural check of a child read from the node at
// (d, at) on side (bit d): its kind is known and, for a leaf, its path shares
// the node's first d bits and has bit d = side.
func checkChild(c Ref, at common.Hash, d int, side byte) error {
	switch c.Kind {
	case RefEmpty, RefInner:
		return nil
	case RefLeaf:
	default:
		return fmt.Errorf("smt: corrupted store: child of kind %d in the node at depth %d", c.Kind, d)
	}
	full := d / 8
	off := PathBit(c.Path, d) != side
	if !off && full > 0 && string(c.Path[:full]) != string(at[:full]) {
		off = true
	}
	if rem := d % 8; !off && rem != 0 {
		mask := byte(0xFF) << (8 - uint(rem))
		off = c.Path[full]&mask != at[full]&mask
	}
	if off {
		return fmt.Errorf("smt: corrupted store: leaf %x is not under the node at depth %d, path %x, side %d", c.Path, d, at, side)
	}
	return nil
}

// leavesOf returns the leaves of a subtree that held at most the leaf
// *existing (nil: nothing) after changes, sorted by path. A change naming
// existing's path replaces or removes it; rewriting its value yields a
// reference equal to *existing.
func (u *treeUpdater) leavesOf(existing *Ref, changes []Change) []Ref {
	out := make([]Ref, 0, len(changes)+1)
	for _, c := range changes {
		if existing != nil && !pathLess(c.Path, existing.Path) {
			if c.Path != existing.Path {
				out = append(out, *existing)
			}
			existing = nil
		}
		if c.removes() {
			continue
		}
		out = append(out, Ref{Kind: RefLeaf, Path: c.Path, Hash: LeafHash(u.t, c.Path, c.Value)})
	}
	if existing != nil {
		out = append(out, *existing)
	}
	return out
}

// build returns the reference of a subtree at depth d holding exactly
// leaves (sorted, distinct paths sharing their first d bits), writing its
// inner nodes. No node exists at or below (d, prefix) when it is called.
func (u *treeUpdater) build(d int, leaves []Ref) (Ref, error) {
	switch len(leaves) {
	case 0:
		return Ref{}, nil
	case 1:
		return leaves[0], nil
	}
	if d >= treePathBits {
		return Ref{}, fmt.Errorf("smt: %d leaves share all %d path bits", len(leaves), treePathBits)
	}
	k := splitRefs(leaves, d)
	left, err := u.build(d+1, leaves[:k])
	if err != nil {
		return Ref{}, err
	}
	right, err := u.build(d+1, leaves[k:])
	if err != nil {
		return Ref{}, err
	}
	return u.join(d, leaves[0].Path, left, right), nil
}

// join returns the reference of the subtree at (d, at) with children left
// and right, keeping the store in step: a subtree with no leaf or with one
// leaf has no node (it collapses to EMPTY or to that leaf), anything else
// is an inner node stored at (d, at).
func (u *treeUpdater) join(d int, at common.Hash, left, right Ref) Ref {
	var single *Ref
	switch {
	case left.Kind == RefEmpty && right.Kind == RefEmpty:
		single = &Ref{}
	case left.Kind == RefEmpty && right.Kind == RefLeaf:
		single = &right
	case right.Kind == RefEmpty && left.Kind == RefLeaf:
		single = &left
	}
	if single != nil {
		u.ns.DeleteNode(uint16(d), at)
		return *single
	}
	u.ns.PutNode(uint16(d), at, left, right)
	return Ref{Kind: RefInner, Hash: InnerHash(u.t, left.RootHash(), right.RootHash())}
}
