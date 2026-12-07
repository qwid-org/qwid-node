package stateDB

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/blake2b"
)

// memNodeStore is a map-backed NodeStore keyed by NodeKeySuffix, counting
// every call.
type memNodeStore struct {
	nodes                  map[string][2]Ref
	reads, writes, deletes int
}

func newMemNodeStore() *memNodeStore { return &memNodeStore{nodes: map[string][2]Ref{}} }

func (m *memNodeStore) GetNode(depth uint16, path common.Hash) (Ref, Ref, bool, error) {
	m.reads++
	n, ok := m.nodes[string(NodeKeySuffix(depth, path))]
	return n[0], n[1], ok, nil
}

func (m *memNodeStore) PutNode(depth uint16, path common.Hash, left, right Ref) {
	m.writes++
	m.nodes[string(NodeKeySuffix(depth, path))] = [2]Ref{left, right}
}

func (m *memNodeStore) DeleteNode(depth uint16, path common.Hash) {
	m.deletes++
	delete(m.nodes, string(NodeKeySuffix(depth, path)))
}

func (m *memNodeStore) clone() *memNodeStore {
	c := newMemNodeStore()
	for k, v := range m.nodes {
		c.nodes[k] = v
	}
	return c
}

func (m *memNodeStore) resetCounters() { m.reads, m.writes, m.deletes = 0, 0, 0 }

// storeDiff describes how two stores differ ("" when equal).
func storeDiff(a, b *memNodeStore) string {
	var d []string
	for k, v := range a.nodes {
		w, ok := b.nodes[k]
		if !ok {
			d = append(d, fmt.Sprintf("only in first: %x", k))
		} else if v != w {
			d = append(d, fmt.Sprintf("differs: %x", k))
		}
	}
	for k := range b.nodes {
		if _, ok := a.nodes[k]; !ok {
			d = append(d, fmt.Sprintf("only in second: %x", k))
		}
	}
	sort.Strings(d)
	if len(d) > 5 {
		d = append(d[:5], fmt.Sprintf("... %d differences", len(d)))
	}
	return strings.Join(d, "; ")
}

// checkReachable verifies that the store holds exactly the nodes reachable
// from root, that every stored node hashes to its parent's reference, that
// no stored node could collapse (no node with two empty children or an
// empty and a leaf child) and that every leaf sits under its own path.
func checkReachable(tags TreeTags, ns *memNodeStore, root Ref) error {
	seen := map[string]bool{}
	var walk func(d int, at common.Hash, ref Ref) error
	walk = func(d int, at common.Hash, ref Ref) error {
		switch ref.Kind {
		case RefEmpty:
			return nil
		case RefLeaf:
			for i := 0; i < d; i++ {
				if PathBit(ref.Path, i) != PathBit(at, i) {
					return fmt.Errorf("leaf %x at depth %d is off its path (bit %d)", ref.Path, d, i)
				}
			}
			return nil
		case RefInner:
			if d >= 256 {
				return fmt.Errorf("inner node at depth %d", d)
			}
			k := string(NodeKeySuffix(uint16(d), at))
			n, ok := ns.nodes[k]
			if !ok {
				return fmt.Errorf("missing node at depth %d key %x", d, k)
			}
			seen[k] = true
			l, r := n[0], n[1]
			if InnerHash(tags, l.RootHash(), r.RootHash()) != ref.Hash {
				return fmt.Errorf("node at depth %d does not hash to its reference", d)
			}
			if (l.Kind == RefEmpty && r.Kind != RefInner) || (r.Kind == RefEmpty && l.Kind != RefInner) {
				return fmt.Errorf("node at depth %d should have collapsed (%d, %d)", d, l.Kind, r.Kind)
			}
			lat, rat := at, at
			lat[d/8] &^= 1 << (7 - uint(d%8))
			rat[d/8] |= 1 << (7 - uint(d%8))
			if err := walk(d+1, lat, l); err != nil {
				return err
			}
			return walk(d+1, rat, r)
		}
		return fmt.Errorf("bad kind %d", ref.Kind)
	}
	if err := walk(0, common.Hash{}, root); err != nil {
		return err
	}
	for k := range ns.nodes {
		if !seen[k] {
			return fmt.Errorf("orphan node %x (%d stored, %d reachable)", k, len(ns.nodes), len(seen))
		}
	}
	return nil
}

func set(p, v common.Hash) Change { return Change{Path: p, Value: v} }
func del(p common.Hash) Change    { return Change{Path: p, Delete: true} }

func mustUpdate(t testing.TB, tags TreeTags, ns NodeStore, root Ref, changes ...Change) Ref {
	t.Helper()
	r, err := UpdateTree(tags, ns, root, changes)
	if err != nil {
		t.Fatalf("UpdateTree: %v", err)
	}
	return r
}

// buildFresh builds the tree of pairs in one batch on an empty store.
func buildFresh(t testing.TB, tags TreeTags, pairs map[common.Hash]common.Hash) (*memNodeStore, Ref) {
	t.Helper()
	ns := newMemNodeStore()
	var cs []Change
	for p, v := range pairs {
		cs = append(cs, set(p, v))
	}
	return ns, mustUpdate(t, tags, ns, Ref{}, cs...)
}

func vecHash(t *testing.T, s string) common.Hash {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 32 {
		t.Fatalf("bad 32-byte hex %q", s)
	}
	return common.Hash(b)
}

func decodeHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("bad hex %q", s)
	}
	return b
}

func loadSMTVectors(t *testing.T) smtVectorFile {
	t.Helper()
	b, err := os.ReadFile(smtVectorsPath)
	if err != nil {
		t.Fatalf("reading vectors: %v", err)
	}
	var f smtVectorFile
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatalf("decoding vectors: %v", err)
	}
	return f
}

func findVector(t *testing.T, f smtVectorFile, name string) smtTreeVector {
	t.Helper()
	for _, v := range f.Trees {
		if v.Name == name {
			return v
		}
	}
	t.Fatalf("vector %q missing", name)
	return smtTreeVector{}
}

func blakeInline(parts ...[]byte) common.Hash {
	var b []byte
	for _, p := range parts {
		b = append(b, p...)
	}
	return common.Hash(blake2b.Sum256(b))
}

// TestVectors: the reference AND UpdateTree (batch by batch, and change by
// change) reproduce every frozen root; the first vectors are also checked
// against blake2b written out inline.
func TestVectors(t *testing.T) {
	f := loadSMTVectors(t)
	names := map[string]bool{}
	for _, v := range f.Trees {
		names[v.Name] = true
	}
	for _, want := range []string{"empty", "one-leaf", "two-leaves-split-at-bit-0", "two-leaves-sharing-1-bits",
		"two-leaves-sharing-7-bits", "two-leaves-sharing-8-bits", "two-leaves-sharing-9-bits", "three-leaves",
		"two-leaves-sharing-255-bits", "random-100", "random-sequence-300", "contract-tree-3-records"} {
		if !names[want] {
			t.Errorf("vector %q missing from %s", want, smtVectorsPath)
		}
	}
	for _, v := range f.Trees {
		t.Run(v.Name, func(t *testing.T) {
			tags, err := treeTagsByName(v.Tree)
			if err != nil {
				t.Fatal(err)
			}
			pairs := map[common.Hash]common.Hash{}
			batch, single := newMemNodeStore(), newMemNodeStore()
			var batchRoot, singleRoot Ref
			for i, st := range v.Steps {
				var cs []Change
				for _, l := range st.Set {
					p, val := vecHash(t, l.Path), vecHash(t, l.Value)
					if l.Key != "" && PathOf(decodeHex(t, l.Key)) != p {
						t.Fatalf("step %d: path is not PathOf(key) for key %s", i, l.Key)
					}
					pairs[p] = val
					cs = append(cs, set(p, val))
				}
				for _, s := range st.Delete {
					p := vecHash(t, s)
					delete(pairs, p)
					cs = append(cs, del(p))
				}
				want := vecHash(t, st.Root)
				if got := ReferenceRoot(tags, pairs); got != want {
					t.Fatalf("step %d: ReferenceRoot %x, vector %x", i, got, want)
				}
				batchRoot = mustUpdate(t, tags, batch, batchRoot, cs...)
				if got := batchRoot.RootHash(); got != want {
					t.Fatalf("step %d: UpdateTree (batch) %x, vector %x", i, got, want)
				}
				for _, c := range cs {
					singleRoot = mustUpdate(t, tags, single, singleRoot, c)
				}
				if got := singleRoot.RootHash(); got != want {
					t.Fatalf("step %d: UpdateTree (one by one) %x, vector %x", i, got, want)
				}
				if err := checkReachable(tags, batch, batchRoot); err != nil {
					t.Fatalf("step %d: %v", i, err)
				}
				if d := storeDiff(batch, single); d != "" {
					t.Fatalf("step %d: batch and one-by-one stores differ: %s", i, d)
				}
			}
		})
	}

	// Inline hand checks: the hashing written out with blake2b.
	if got := vecHash(t, findVector(t, f, "empty").Steps[0].Root); got != (common.Hash{}) || EmptyRoot != (common.Hash{}) {
		t.Fatalf("empty root is %x, want 32 zero bytes", got)
	}
	one := findVector(t, f, "one-leaf").Steps[0]
	p1, v1 := vecHash(t, one.Set[0].Path), vecHash(t, one.Set[0].Value)
	if want := blakeInline([]byte{0x00}, p1[:], v1[:]); vecHash(t, one.Root) != want {
		t.Fatalf("one-leaf root is not H(0x00 || path || V)")
	}
	two := findVector(t, f, "two-leaves-split-at-bit-0").Steps[0]
	a, av := vecHash(t, two.Set[0].Path), vecHash(t, two.Set[0].Value)
	b, bv := vecHash(t, two.Set[1].Path), vecHash(t, two.Set[1].Value)
	if a[0]>>7 != 0 || b[0]>>7 != 1 {
		t.Fatalf("split-at-bit-0 paths do not split at bit 0")
	}
	la, lb := blakeInline([]byte{0x00}, a[:], av[:]), blakeInline([]byte{0x00}, b[:], bv[:])
	if want := blakeInline([]byte{0x01}, la[:], lb[:]); vecHash(t, two.Root) != want {
		t.Fatalf("split-at-bit-0 root is not H(0x01 || leaf(a) || leaf(b))")
	}
	// Sharing one bit: an inner node with an EMPTY side above the split
	// (a chain is not skipped).
	s1 := findVector(t, f, "two-leaves-sharing-1-bits").Steps[0]
	a, av = vecHash(t, s1.Set[0].Path), vecHash(t, s1.Set[0].Value)
	b, bv = vecHash(t, s1.Set[1].Path), vecHash(t, s1.Set[1].Value)
	if a[0]>>7 != b[0]>>7 || (a[0]>>6)&1 != 0 || (b[0]>>6)&1 != 1 {
		t.Fatalf("sharing-1 paths do not share exactly bit 0")
	}
	la, lb = blakeInline([]byte{0x00}, a[:], av[:]), blakeInline([]byte{0x00}, b[:], bv[:])
	below := blakeInline([]byte{0x01}, la[:], lb[:])
	var zero [32]byte
	want := blakeInline([]byte{0x01}, below[:], zero[:])
	if a[0]>>7 == 1 {
		want = blakeInline([]byte{0x01}, zero[:], below[:])
	}
	if vecHash(t, s1.Root) != want {
		t.Fatalf("sharing-1 root is not inner(inner(leaf a, leaf b), EMPTY)")
	}

	// Records: token hash and record hash recomputed, the full one inline.
	recHashes := map[string]common.Hash{}
	for _, r := range f.Records {
		th := EmptyRoot
		if r.Token != nil {
			th = TokenHash(r.Token.RegHeight, r.Token.Decimals, decodeHex(t, r.Token.Name), decodeHex(t, r.Token.Symbol))
			name, sym := decodeHex(t, r.Token.Name), decodeHex(t, r.Token.Symbol)
			u64 := func(v uint64) []byte {
				var b [8]byte
				for i := range b {
					b[i] = byte(v >> (8 * i))
				}
				return b[:]
			}
			inline := blakeInline([]byte{0x05}, u64(uint64(r.Token.RegHeight)), u64(uint64(r.Token.Decimals)),
				u64(uint64(len(name))), name, u64(uint64(len(sym))), sym)
			if th != inline {
				t.Fatalf("record %s: TokenHash differs from the inline encoding", r.Name)
			}
			code, st := vecHash(t, r.CodeHash), vecHash(t, r.StorageRoot)
			rec := blakeInline([]byte{0x04}, u64(r.Nonce), code[:], st[:], th[:])
			if rec != vecHash(t, r.RecordHash) {
				t.Fatalf("record %s: record hash differs from the inline encoding", r.Name)
			}
		}
		if th != vecHash(t, r.TokenHash) {
			t.Fatalf("record %s: token hash %x, vector %s", r.Name, th, r.TokenHash)
		}
		rh := RecordHash(r.Nonce, vecHash(t, r.CodeHash), vecHash(t, r.StorageRoot), th)
		if rh != vecHash(t, r.RecordHash) {
			t.Fatalf("record %s: RecordHash %x, vector %s", r.Name, rh, r.RecordHash)
		}
		recHashes[r.Address] = rh
	}
	ct := findVector(t, f, "contract-tree-3-records").Steps[0]
	if len(ct.Set) != 3 || len(f.Records) != 3 {
		t.Fatalf("contract tree vector must cover the 3 records")
	}
	for _, l := range ct.Set {
		if recHashes[l.Key] != vecHash(t, l.Value) {
			t.Fatalf("contract tree leaf for %s is not that address's record hash", l.Key)
		}
	}
}

// heapPermutations calls f with every permutation of n indices.
func heapPermutations(n int, f func([]int)) {
	idx := make([]int, n)
	for i := range idx {
		idx[i] = i
	}
	var gen func(k int)
	gen = func(k int) {
		if k == 1 {
			f(idx)
			return
		}
		for i := 0; i < k; i++ {
			gen(k - 1)
			if k%2 == 0 {
				idx[i], idx[k-1] = idx[k-1], idx[i]
			} else {
				idx[0], idx[k-1] = idx[k-1], idx[0]
			}
		}
	}
	gen(n)
}

func orderTestPairs() []Change {
	a, b := pathSharing(9)
	c, d := pathSharing(0)
	e, g := pathSharing(200)
	return []Change{
		set(a, vectorHash("ord", 0)), set(b, vectorHash("ord", 1)), set(c, vectorHash("ord", 2)),
		set(d, vectorHash("ord", 3)), set(e, vectorHash("ord", 4)), set(g, vectorHash("ord", 5)),
	}
}

// TestOrderIndependence: all 720 permutations of 6 inserts, applied one by
// one, give one root and one store; so do different batchings.
func TestOrderIndependence(t *testing.T) {
	cs := orderTestPairs()
	pairs := map[common.Hash]common.Hash{}
	for _, c := range cs {
		pairs[c.Path] = c.Value
	}
	wantRoot := ReferenceRoot(StorageTreeTags, pairs)
	var first *memNodeStore
	count := 0
	heapPermutations(len(cs), func(perm []int) {
		count++
		ns := newMemNodeStore()
		var root Ref
		for _, i := range perm {
			root = mustUpdate(t, StorageTreeTags, ns, root, cs[i])
		}
		if root.RootHash() != wantRoot {
			t.Fatalf("permutation %v: root %x, reference %x", perm, root.RootHash(), wantRoot)
		}
		if first == nil {
			first = ns
			if err := checkReachable(StorageTreeTags, ns, root); err != nil {
				t.Fatal(err)
			}
		} else if d := storeDiff(first, ns); d != "" {
			t.Fatalf("permutation %v: store differs: %s", perm, d)
		}
	})
	if count != 720 {
		t.Fatalf("%d permutations, want 720", count)
	}
	for _, split := range [][]int{{6}, {2, 4}, {3, 3}, {1, 1, 4}, {5, 1}} {
		ns := newMemNodeStore()
		var root Ref
		at := 0
		for _, n := range split {
			batch := append([]Change(nil), cs[at:at+n]...)
			// reverse within the batch, too
			for i, j := 0, len(batch)-1; i < j; i, j = i+1, j-1 {
				batch[i], batch[j] = batch[j], batch[i]
			}
			root = mustUpdate(t, StorageTreeTags, ns, root, batch...)
			at += n
		}
		if root.RootHash() != wantRoot {
			t.Fatalf("batching %v: root differs", split)
		}
		if d := storeDiff(first, ns); d != "" {
			t.Fatalf("batching %v: store differs: %s", split, d)
		}
	}
}

func randomPairs(label string, n int) map[common.Hash]common.Hash {
	m := map[common.Hash]common.Hash{}
	for i := 0; i < n; i++ {
		k := vectorHash(label+"/key", i)
		m[PathOf(k[:])] = vectorHash(label+"/value", i)
	}
	return m
}

// TestDeleteRestoresRoot: insert then delete, of a fresh leaf next to an
// existing one (long shared prefix), in an empty region, and of an existing
// leaf deleted and re-inserted: root and node store equal what they were.
func TestDeleteRestoresRoot(t *testing.T) {
	pairs := randomPairs("restore", 50)
	ns, root := buildFresh(t, StorageTreeTags, pairs)
	before, beforeRoot := ns.clone(), root
	var some common.Hash
	for p := range pairs {
		some = p
		break
	}
	near := some
	near[25] ^= 0x01 // shares 207 bits with an existing leaf
	far := PathOf([]byte("restore/absent"))
	for _, p := range []common.Hash{near, far} {
		root = mustUpdate(t, StorageTreeTags, ns, root, set(p, vectorHash("restore/new", 0)))
		if root == beforeRoot {
			t.Fatalf("insert did not change the root")
		}
		root = mustUpdate(t, StorageTreeTags, ns, root, del(p))
		if root != beforeRoot {
			t.Fatalf("delete after insert: root %x, before %x", root.RootHash(), beforeRoot.RootHash())
		}
		if d := storeDiff(before, ns); d != "" {
			t.Fatalf("delete after insert: store differs: %s", d)
		}
	}
	root = mustUpdate(t, StorageTreeTags, ns, root, del(some))
	root = mustUpdate(t, StorageTreeTags, ns, root, set(some, pairs[some]))
	if root != beforeRoot {
		t.Fatalf("re-insert after delete: root differs")
	}
	if d := storeDiff(before, ns); d != "" {
		t.Fatalf("re-insert after delete: store differs: %s", d)
	}
}

// TestCollapseLeavesNoNodeBelow: two leaves sharing 9 bits, one deleted: no
// node remains; three leaves, one deleted: exactly the nodes of the
// remaining pair.
func TestCollapseLeavesNoNodeBelow(t *testing.T) {
	a, b := pathSharing(9)
	ns := newMemNodeStore()
	root := mustUpdate(t, StorageTreeTags, ns, Ref{}, set(a, vectorHash("c", 0)), set(b, vectorHash("c", 1)))
	if len(ns.nodes) != 10 {
		t.Fatalf("two leaves sharing 9 bits: %d nodes, want 10 (depths 0..9)", len(ns.nodes))
	}
	root = mustUpdate(t, StorageTreeTags, ns, root, del(b))
	if len(ns.nodes) != 0 {
		t.Fatalf("after the collapse %d nodes remain", len(ns.nodes))
	}
	if root.Kind != RefLeaf || root.Hash != LeafHash(StorageTreeTags, a, vectorHash("c", 0)) {
		t.Fatalf("collapsed root is not the remaining leaf")
	}

	x, y := pathSharing(5)
	z := x
	z[0] ^= 1 << 5
	for _, gone := range []common.Hash{x, y, z} {
		ns := newMemNodeStore()
		all := map[common.Hash]common.Hash{x: vectorHash("c3", 0), y: vectorHash("c3", 1), z: vectorHash("c3", 2)}
		var cs []Change
		for p, v := range all {
			cs = append(cs, set(p, v))
		}
		root := mustUpdate(t, StorageTreeTags, ns, Ref{}, cs...)
		root = mustUpdate(t, StorageTreeTags, ns, root, del(gone))
		delete(all, gone)
		want, wantRoot := buildFresh(t, StorageTreeTags, all)
		if root != wantRoot {
			t.Fatalf("three leaves minus %x: root differs from the pair's", gone[:2])
		}
		if d := storeDiff(want, ns); d != "" {
			t.Fatalf("three leaves minus %x: store differs from the pair's: %s", gone[:2], d)
		}
	}
}

// TestDeepCollapse: two leaves differing only at bit 255 sit under a chain
// of 256 inner nodes; deleting one deletes all of them.
func TestDeepCollapse(t *testing.T) {
	a, b := pathSharing(255)
	c := PathOf([]byte("deep/other"))
	ns := newMemNodeStore()
	root := mustUpdate(t, StorageTreeTags, ns, Ref{}, set(a, vectorHash("d", 0)), set(b, vectorHash("d", 1)), set(c, vectorHash("d", 2)))
	if len(ns.nodes) < 256 {
		t.Fatalf("%d nodes, want at least 256", len(ns.nodes))
	}
	if err := checkReachable(StorageTreeTags, ns, root); err != nil {
		t.Fatal(err)
	}
	root = mustUpdate(t, StorageTreeTags, ns, root, del(a))
	want, wantRoot := buildFresh(t, StorageTreeTags, map[common.Hash]common.Hash{b: vectorHash("d", 1), c: vectorHash("d", 2)})
	if root != wantRoot || storeDiff(want, ns) != "" {
		t.Fatalf("deep collapse left %d nodes, fresh pair has %d", len(ns.nodes), len(want.nodes))
	}
	root = mustUpdate(t, StorageTreeTags, ns, root, del(c), del(b))
	if root.Kind != RefEmpty || len(ns.nodes) != 0 {
		t.Fatalf("deleting everything left root kind %d and %d nodes", root.Kind, len(ns.nodes))
	}
}

// TestEmptyTreeHasNoNodes: the empty tree has root EMPTY and no node; so has
// a tree whose leaves were all deleted.
func TestEmptyTreeHasNoNodes(t *testing.T) {
	ns := newMemNodeStore()
	root := mustUpdate(t, StorageTreeTags, ns, Ref{}, del(PathOf([]byte("x"))))
	if root.Kind != RefEmpty || root.RootHash() != EmptyRoot || len(ns.nodes) != 0 || ns.writes+ns.deletes != 0 {
		t.Fatalf("empty tree: root %+v, %d nodes, %d writes", root, len(ns.nodes), ns.writes+ns.deletes)
	}
	pairs := randomPairs("empty", 200)
	ns, root = buildFresh(t, StorageTreeTags, pairs)
	var cs []Change
	for p := range pairs {
		cs = append(cs, del(p))
	}
	root = mustUpdate(t, StorageTreeTags, ns, root, cs...)
	if root.Kind != RefEmpty || len(ns.nodes) != 0 {
		t.Fatalf("all deleted: root kind %d, %d nodes", root.Kind, len(ns.nodes))
	}
}

// TestLeafHashIndependentOfDepth: a leaf's reference hash is the same alone
// at the root and deep under a neighbour sharing 9 bits.
func TestLeafHashIndependentOfDepth(t *testing.T) {
	a, b := pathSharing(9)
	va, vb := vectorHash("lh", 0), vectorHash("lh", 1)
	alone := mustUpdate(t, StorageTreeTags, newMemNodeStore(), Ref{}, set(a, va))
	if alone.Kind != RefLeaf || alone.Hash != LeafHash(StorageTreeTags, a, va) || alone.Path != a {
		t.Fatalf("one-leaf root is not the leaf reference")
	}
	if alone.Hash != blakeInline([]byte{0x00}, a[:], va[:]) {
		t.Fatalf("LeafHash is not H(0x00 || path || V)")
	}
	ns := newMemNodeStore()
	mustUpdate(t, StorageTreeTags, ns, Ref{}, set(a, va), set(b, vb))
	l, r, ok, _ := ns.GetNode(9, a)
	if !ok {
		t.Fatalf("no node at depth 9")
	}
	if PathBit(a, 9) == 1 {
		l, r = r, l
	}
	if l != alone || r.Hash != LeafHash(StorageTreeTags, b, vb) {
		t.Fatalf("leaf at depth 10 differs from the leaf alone")
	}
}

// TestTagsSeparateTrees: the same pairs under storage and contract tags give
// different roots (one leaf and many).
func TestTagsSeparateTrees(t *testing.T) {
	for _, n := range []int{1, 2, 30} {
		pairs := randomPairs("tags", n)
		_, s := buildFresh(t, StorageTreeTags, pairs)
		_, c := buildFresh(t, ContractTreeTags, pairs)
		if s.RootHash() == c.RootHash() {
			t.Fatalf("%d pairs: storage and contract roots equal", n)
		}
		if s.RootHash() != ReferenceRoot(StorageTreeTags, pairs) || c.RootHash() != ReferenceRoot(ContractTreeTags, pairs) {
			t.Fatalf("%d pairs: root differs from the reference", n)
		}
	}
}

// TestNoChangeWritesNothing: rewriting held values, deleting absent paths
// (in an empty region, next to a leaf, under an inner node) and setting an
// absent path to zero write and delete nothing and keep the root.
func TestNoChangeWritesNothing(t *testing.T) {
	pairs := randomPairs("nochange", 100)
	ns, root := buildFresh(t, StorageTreeTags, pairs)
	before := ns.clone()
	var cs []Change
	i := 0
	for p, v := range pairs {
		if i++; i > 10 {
			break
		}
		cs = append(cs, set(p, v))
		near := p
		near[31] ^= 0x80
		cs = append(cs, del(near))
	}
	cs = append(cs, del(PathOf([]byte("absent-1"))), set(PathOf([]byte("absent-2")), common.Hash{}))
	ns.resetCounters()
	got := mustUpdate(t, StorageTreeTags, ns, root, cs...)
	if got != root {
		t.Fatalf("no-op changes moved the root")
	}
	if ns.writes != 0 || ns.deletes != 0 {
		t.Fatalf("no-op changes wrote %d and deleted %d nodes", ns.writes, ns.deletes)
	}
	if d := storeDiff(before, ns); d != "" {
		t.Fatalf("store changed: %s", d)
	}
	ns.resetCounters()
	if got := mustUpdate(t, StorageTreeTags, ns, root); got != root || ns.reads+ns.writes+ns.deletes != 0 {
		t.Fatalf("no changes touched the store")
	}
	// A one-leaf tree: rewriting its value writes nothing either.
	one := newMemNodeStore()
	p, v := PathOf([]byte("one")), vectorHash("one", 0)
	r := mustUpdate(t, StorageTreeTags, one, Ref{}, set(p, v))
	if got := mustUpdate(t, StorageTreeTags, one, r, set(p, v), del(PathOf([]byte("two")))); got != r || one.writes+one.deletes != 0 {
		t.Fatalf("one-leaf no-op wrote")
	}
}

// TestZeroValueIsDelete: setting a value of zero removes the path exactly
// like a delete.
func TestZeroValueIsDelete(t *testing.T) {
	pairs := randomPairs("zero", 40)
	a, ra := buildFresh(t, StorageTreeTags, pairs)
	b, rb := a.clone(), ra
	var some []common.Hash
	for p := range pairs {
		if len(some) == 5 {
			break
		}
		some = append(some, p)
	}
	for _, p := range some {
		ra = mustUpdate(t, StorageTreeTags, a, ra, set(p, common.Hash{}))
		rb = mustUpdate(t, StorageTreeTags, b, rb, del(p))
		delete(pairs, p)
	}
	if ra != rb || storeDiff(a, b) != "" || ra.RootHash() != ReferenceRoot(StorageTreeTags, pairs) {
		t.Fatalf("zero value and delete differ")
	}
}

func TestUpdateTreeRejectsTwoChangesOfOnePath(t *testing.T) {
	p := PathOf([]byte("dup"))
	for _, cs := range [][]Change{
		{set(p, vectorHash("dup", 0)), set(p, vectorHash("dup", 1))},
		{set(p, vectorHash("dup", 0)), del(p)},
		{set(p, vectorHash("dup", 0)), set(p, vectorHash("dup", 0))},
	} {
		ns := newMemNodeStore()
		if _, err := UpdateTree(StorageTreeTags, ns, Ref{}, cs); err == nil {
			t.Fatalf("two changes of one path accepted")
		}
		if len(ns.nodes) != 0 {
			t.Fatalf("a refused batch wrote nodes")
		}
	}
}

func TestUpdateTreeMissingNodeIsAnError(t *testing.T) {
	_, root := buildFresh(t, StorageTreeTags, randomPairs("missing", 10))
	if _, err := UpdateTree(StorageTreeTags, newMemNodeStore(), root, []Change{set(PathOf([]byte("m")), vectorHash("m", 0))}); err == nil {
		t.Fatalf("an inner reference without its node was accepted")
	}
}

// TestCorruptedLeafChildIsAnError: a stored node whose leaf child is on
// the wrong side (or off the node's prefix) makes UpdateTree fail and leave
// the caller's root unchanged.
func TestCorruptedLeafChildIsAnError(t *testing.T) {
	x, y := pathSharing(5)
	z := x
	z[0] ^= 1 << 5 // leaves x and y at bit 2
	newTree := func() (*memNodeStore, Ref) {
		ns := newMemNodeStore()
		return ns, mustUpdate(t, StorageTreeTags, ns, Ref{}, set(x, vectorHash("cor", 0)), set(y, vectorHash("cor", 1)), set(z, vectorHash("cor", 2)))
	}
	corrupt := []struct {
		name string
		edit func(n [2]Ref) [2]Ref
	}{
		{"swapped", func(n [2]Ref) [2]Ref { return [2]Ref{n[1], n[0]} }},
		{"off prefix", func(n [2]Ref) [2]Ref {
			for i := range n {
				if n[i].Kind == RefLeaf {
					n[i].Path[0] ^= 0x80 // bit 0: no longer under the node at depth 2
				}
			}
			return n
		}},
	}
	for _, c := range corrupt {
		ns, root := newTree()
		k := string(NodeKeySuffix(2, z))
		n, ok := ns.nodes[k]
		if !ok || (n[0].Kind != RefLeaf && n[1].Kind != RefLeaf) {
			t.Fatalf("no node with a leaf child at depth 2")
		}
		ns.nodes[k] = c.edit(n)
		got, err := UpdateTree(StorageTreeTags, ns, root, []Change{set(PathOf([]byte("cor/new")), vectorHash("cor", 3)), set(z, vectorHash("cor", 4)), set(x, vectorHash("cor", 5))})
		if err == nil || !strings.Contains(err.Error(), "corrupted store") {
			t.Fatalf("%s: UpdateTree over a corrupted node: err %v", c.name, err)
		}
		if got != root {
			t.Fatalf("%s: the root changed on error", c.name)
		}
	}
	// A child of unknown kind is refused too.
	ns, root := newTree()
	k := string(NodeKeySuffix(2, z))
	n := ns.nodes[k]
	n[0].Kind = 7
	ns.nodes[k] = n
	if _, err := UpdateTree(StorageTreeTags, ns, root, []Change{set(z, vectorHash("cor", 6))}); err == nil {
		t.Fatalf("a child of unknown kind was accepted")
	}
}

func TestRefEncodeDecode(t *testing.T) {
	refs := []Ref{
		{},
		{Kind: RefLeaf, Path: vectorHash("ref", 0), Hash: vectorHash("ref", 1)},
		{Kind: RefInner, Hash: vectorHash("ref", 2)},
	}
	var all []byte
	for _, r := range refs {
		all = append(all, r.Encode()...)
	}
	if len(all) != 1+65+33 {
		t.Fatalf("encoded length %d", len(all))
	}
	for _, want := range refs {
		got, n, err := DecodeRef(all)
		if err != nil || got != want {
			t.Fatalf("decode: %+v, %v; want %+v", got, err, want)
		}
		all = all[n:]
	}
	for _, bad := range [][]byte{nil, {3}, {1, 0}, append([]byte{2}, make([]byte, 31)...)} {
		if _, _, err := DecodeRef(bad); err == nil {
			t.Fatalf("DecodeRef(%x) accepted", bad)
		}
	}
	if (Ref{}).RootHash() != EmptyRoot {
		t.Fatalf("empty reference hash is not EMPTY")
	}
}

func TestNodeKeySuffix(t *testing.T) {
	var p common.Hash
	for i := range p {
		p[i] = 0xFF
	}
	cases := []struct {
		depth uint16
		want  string
	}{
		{0, "0000"},
		{1, "000180"},
		{7, "0007fe"},
		{8, "0008ff"},
		{9, "0009ff80"},
		{255, "00ff" + strings.Repeat("ff", 31) + "fe"},
	}
	for _, c := range cases {
		if got := hex.EncodeToString(NodeKeySuffix(c.depth, p)); got != c.want {
			t.Fatalf("NodeKeySuffix(%d) = %s, want %s", c.depth, got, c.want)
		}
	}
	// The bits past depth do not matter.
	a, b := pathSharing(9)
	if string(NodeKeySuffix(9, a)) != string(NodeKeySuffix(9, b)) || string(NodeKeySuffix(10, a)) == string(NodeKeySuffix(10, b)) {
		t.Fatalf("node keys do not follow the first depth bits")
	}
}

func TestPathBit(t *testing.T) {
	var p common.Hash
	p[0] = 0x80
	p[1] = 0x01
	p[31] = 0x01
	for i := 0; i < 256; i++ {
		want := byte(0)
		if i == 0 || i == 15 || i == 255 {
			want = 1
		}
		if PathBit(p, i) != want {
			t.Fatalf("PathBit(%d) = %d", i, PathBit(p, i))
		}
	}
	if PathOf([]byte("abc")) != blakeInline([]byte("abc")) {
		t.Fatalf("PathOf is not the untagged hash of the key")
	}
}
