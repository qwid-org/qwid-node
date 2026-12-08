package stateDB

// Stage 3F Task 1: the native key space of the store, in memory (design
// sec. 1.1, 1.2, 3.1). Overlay, fenced read cache, Scan, the native tree.

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

// nativeRec names one native record.
type nativeRec struct {
	typ byte
	key string
}

// nvKey is the backend key of (typ, key): NV + typ + key.
func nvKey(typ byte, key []byte) []byte {
	return append(append(append([]byte{}, common.NativeValueDBPrefix[:]...), typ), key...)
}

// referenceNativeRoot is the native root of the committed records of m,
// computed with the naive reference.
func referenceNativeRoot(m map[nativeRec][]byte) common.Hash {
	pairs := map[common.Hash]common.Hash{}
	for r, v := range m {
		if r.typ >= NativeLocalTypeMin {
			continue
		}
		pairs[NativePath(r.typ, []byte(r.key))] = NativeLeafValue(r.typ, v)
	}
	return ReferenceRoot(NativeTreeTags, pairs)
}

// seedNativeBackend writes the records of m into b as a persist point would
// (NV values, and the NT nodes of the tree over the committed ones) and
// returns the root reference of that tree. Task 1 has no EM field for it:
// openNativeOver installs it into the space directly.
func seedNativeBackend(t testing.TB, b Backend, m map[nativeRec][]byte) Ref {
	t.Helper()
	ns := newMemNodeStore()
	var changes []Change
	var puts []KV
	for r, v := range m {
		puts = append(puts, KV{Key: nvKey(r.typ, []byte(r.key)), Value: append([]byte{}, v...)})
		if r.typ < NativeLocalTypeMin {
			changes = append(changes, Change{Path: NativePath(r.typ, []byte(r.key)), Value: NativeLeafValue(r.typ, v)})
		}
	}
	root, err := UpdateTree(NativeTreeTags, ns, Ref{}, changes)
	if err != nil {
		t.Fatalf("building the seeded native tree: %v", err)
	}
	for suffix, n := range ns.nodes {
		puts = append(puts, KV{Key: nativeNodeKey(suffix), Value: encodeNode(n[0], n[1])})
	}
	if err := b.Write("seed", puts, nil); err != nil {
		t.Fatalf("seeding the backend: %v", err)
	}
	return root
}

// openNativeOver opens a store over b whose native tree root (persisted) is
// root.
func openNativeOver(t testing.TB, b Backend, root Ref) *Store {
	t.Helper()
	s, err := OpenStore(b)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	s.native.mu.Lock()
	s.native.baseRoot, s.native.root = root, root
	s.native.mu.Unlock()
	return s
}

func newNativeStore(t testing.TB) (*Store, *MemBackend) {
	t.Helper()
	b := NewMemBackend()
	s, err := OpenStore(b)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	return s, b
}

func mustPut(t testing.TB, n *NativeSpace, typ byte, key, value []byte) {
	t.Helper()
	if err := n.Put(typ, key, value); err != nil {
		t.Fatalf("Put(%#x, %x): %v", typ, key, err)
	}
}

func mustDelete(t testing.TB, n *NativeSpace, typ byte, key []byte) {
	t.Helper()
	if err := n.Delete(typ, key); err != nil {
		t.Fatalf("Delete(%#x, %x): %v", typ, key, err)
	}
}

func mustGet(t testing.TB, n *NativeSpace, typ byte, key []byte) ([]byte, bool) {
	t.Helper()
	v, found, err := n.Get(typ, key)
	if err != nil {
		t.Fatalf("Get(%#x, %x): %v", typ, key, err)
	}
	if found != (v != nil) {
		t.Fatalf("Get(%#x, %x): found %v with value %x", typ, key, found, v)
	}
	return v, found
}

func mustNativeRoot(t testing.TB, s *Store) common.Hash {
	t.Helper()
	r, err := s.NativeRoot()
	if err != nil {
		t.Fatalf("NativeRoot: %v", err)
	}
	return r
}

func TestNativeGetPutDeleteScan(t *testing.T) {
	s, _ := newNativeStore(t)
	n := s.Native()

	if v, found, err := n.Get(0x01, []byte("a")); v != nil || found || err != nil {
		t.Fatalf("absent key: (%x, %v, %v), want (nil, false, nil)", v, found, err)
	}
	mustPut(t, n, 0x01, []byte("a"), []byte("value-a"))
	if v, _ := mustGet(t, n, 0x01, []byte("a")); string(v) != "value-a" {
		t.Fatalf("after Put: %q", v)
	}
	// Another type with the same key is another record.
	if _, found := mustGet(t, n, 0x02, []byte("a")); found {
		t.Fatal("type 0x02 sees type 0x01's record")
	}
	// The returned value is a copy.
	v, _ := mustGet(t, n, 0x01, []byte("a"))
	v[0] = 'X'
	if v2, _ := mustGet(t, n, 0x01, []byte("a")); string(v2) != "value-a" {
		t.Fatalf("Get returned the stored slice: %q", v2)
	}
	// So is the value Put takes.
	in := []byte("value-b")
	mustPut(t, n, 0x01, []byte("b"), in)
	in[0] = 'X'
	if v2, _ := mustGet(t, n, 0x01, []byte("b")); string(v2) != "value-b" {
		t.Fatalf("Put kept the caller's slice: %q", v2)
	}
	mustDelete(t, n, 0x01, []byte("a"))
	if _, found := mustGet(t, n, 0x01, []byte("a")); found {
		t.Fatal("deleted key still found")
	}
	mustDelete(t, n, 0x01, []byte("never")) // deleting an absent key is no error

	// Refusals.
	if err := n.Put(0x01, []byte("e"), nil); err == nil {
		t.Fatal("Put of a nil value accepted")
	}
	if err := n.Put(0x01, []byte("e"), []byte{}); err == nil {
		t.Fatal("Put of an empty value accepted")
	}
	if err := n.Put(0x00, []byte("e"), []byte{1}); err == nil {
		t.Fatal("Put of type 0x00 accepted")
	}
	if err := n.Delete(0x00, []byte("e")); err == nil {
		t.Fatal("Delete of type 0x00 accepted")
	}
	if _, _, err := n.Get(0x00, []byte("e")); err == nil {
		t.Fatal("Get of type 0x00 accepted")
	}
	if _, _, err := n.Scan(0x00, nil, nil, 10); err == nil {
		t.Fatal("Scan of type 0x00 accepted")
	}

	forEachBackend(t, func(t *testing.T, env *storeEnv) { testNativeScan(t, env.b) })
}

// testNativeScan: Scan over 5 backend and 5 overlay keys of type 0x05
// under prefix "p", with keys of other prefixes and types around them.
func testNativeScan(t *testing.T, b2 Backend) {
	n2s := mustOpen(t, b2)
	var puts []KV
	for _, k := range []string{"p1", "p3", "p5", "p7", "p9"} {
		puts = append(puts, KV{Key: nvKey(0x05, []byte(k)), Value: []byte("b-" + k)})
	}
	puts = append(puts,
		KV{Key: nvKey(0x05, []byte("o1")), Value: []byte("b-o1")},
		KV{Key: nvKey(0x05, []byte("q1")), Value: []byte("b-q1")},
		KV{Key: nvKey(0x04, []byte("p2")), Value: []byte("b-04-p2")},
		KV{Key: nvKey(0x06, []byte("p2")), Value: []byte("b-06-p2")},
	)
	if err := b2.Write("seed", puts, nil); err != nil {
		t.Fatal(err)
	}
	n2 := n2s.Native()
	for _, k := range []string{"p0", "p2", "p4", "p6", "p8"} {
		mustPut(t, n2, 0x05, []byte(k), []byte("o-"+k))
	}
	mustDelete(t, n2, 0x05, []byte("p5"))                // a backend key deleted in the overlay
	mustPut(t, n2, 0x05, []byte("p7"), []byte("o-p7"))   // a backend key changed in the overlay
	mustPut(t, n2, 0x04, []byte("p9x"), []byte("o-04"))  // other type
	mustPut(t, n2, 0x05, []byte("zz"), []byte("o-zz"))   // other prefix
	mustDelete(t, n2, 0x05, []byte("p95"))               // a delete of an absent key
	mustPut(t, n2, 0x05, []byte("p97"), []byte("o-p97")) // put then
	mustDelete(t, n2, 0x05, []byte("p97"))               // deleted: never in the backend

	type kv struct{ k, v string }
	scan := func(prefix, after string, limit int) []kv {
		t.Helper()
		var p, a []byte
		if prefix != "" {
			p = []byte(prefix)
		}
		if after != "" {
			a = []byte(after)
		}
		keys, values, err := n2.Scan(0x05, p, a, limit)
		if err != nil {
			t.Fatalf("Scan(%q, %q, %d): %v", prefix, after, limit, err)
		}
		if len(keys) != len(values) {
			t.Fatalf("Scan: %d keys, %d values", len(keys), len(values))
		}
		out := make([]kv, len(keys))
		for i := range keys {
			out[i] = kv{string(keys[i]), string(values[i])}
		}
		return out
	}
	want := []kv{{"p0", "o-p0"}, {"p1", "b-p1"}, {"p2", "o-p2"}, {"p3", "b-p3"}, {"p4", "o-p4"},
		{"p6", "o-p6"}, {"p7", "o-p7"}, {"p8", "o-p8"}, {"p9", "b-p9"}}
	check := func(name string, got, want []kv) {
		t.Helper()
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("%s:\n got %v\nwant %v", name, got, want)
		}
	}
	check("prefix p", scan("p", "", 100), want)
	check("prefix p, limit 3", scan("p", "", 3), want[:3])
	check("prefix p, after p3", scan("p", "p3", 100), want[4:])
	check("prefix p, after p3, limit 2", scan("p", "p3", 2), want[4:6])
	check("prefix p, after p45 (absent)", scan("p", "p45", 100), want[5:])
	check("prefix p, after p9", scan("p", "p9", 100), nil)
	check("prefix p, after a (below the prefix)", scan("p", "a", 2), want[:2])
	check("prefix p, after q (above the prefix)", scan("p", "q", 100), nil)
	check("prefix p, limit 0", scan("p", "", 0), nil)
	all := append([]kv{{"o1", "b-o1"}}, want...)
	all = append(all, kv{"q1", "b-q1"}, kv{"zz", "o-zz"})
	check("no prefix", scan("", "", 100), all)
	check("no prefix, after p8", scan("", "p8", 100), all[len(all)-3:])
	// Paging through with after = the last key returned gives every key once.
	var paged []kv
	after := ""
	for {
		page := scan("", after, 2)
		paged = append(paged, page...)
		if len(page) < 2 {
			break
		}
		after = page[len(page)-1].k
	}
	check("paged", paged, all)
	// A backend page holding only a deleted key: the scan goes on to the
	// next page.
	check("prefix p, after p4, limit 1", scan("p", "p4", 1), want[5:6])

	// The empty key (the single record of a type such as the supply
	// totals) and a key that is a prefix of another.
	if err := b2.Write("seed", []KV{
		{Key: nvKey(0x07, nil), Value: []byte("empty")},
		{Key: nvKey(0x07, []byte("a")), Value: []byte("A")},
	}, nil); err != nil {
		t.Fatal(err)
	}
	mustPut(t, n2, 0x07, []byte("ab"), []byte("AB"))
	if v, _ := mustGet(t, n2, 0x07, nil); string(v) != "empty" {
		t.Fatalf("empty key: %q", v)
	}
	for _, limit := range []int{1, 2, 3, 10} {
		keys, values, err := n2.Scan(0x07, nil, nil, limit)
		if err != nil {
			t.Fatal(err)
		}
		got := fmt.Sprintf("%q %q", keys, values)
		full := fmt.Sprintf("%q %q", [][]byte{{}, []byte("a"), []byte("ab")}, [][]byte{[]byte("empty"), []byte("A"), []byte("AB")})
		if limit >= 3 && got != full {
			t.Fatalf("type 0x07, limit %d: %s", limit, got)
		}
		if len(keys) != min(limit, 3) || len(keys[0]) != 0 {
			t.Fatalf("type 0x07, limit %d: %s", limit, got)
		}
	}
	if keys, _, err := n2.Scan(0x07, []byte("a"), []byte("a"), 10); err != nil || fmt.Sprintf("%q", keys) != `["ab"]` {
		t.Fatalf("type 0x07, prefix a, after a: %q %v", keys, err)
	}
}

// typedKey returns key i of a typed space: 1..3 bytes, sharing prefixes.
func typedKey(i int) []byte {
	return []byte(fmt.Sprintf("%c%d", 'a'+i%7, i))
}

func TestNativeRootMatchesReference(t *testing.T) {
	t.Run("overlay", func(t *testing.T) {
		s, _ := newNativeStore(t)
		if r := mustNativeRoot(t, s); r != EmptyRoot {
			t.Fatalf("empty space: root %x, want EmptyRoot", r)
		}
		n := s.Native()
		model := map[nativeRec][]byte{}
		rng := rand.New(rand.NewSource(31))
		for i := 0; i < 300; i++ {
			typ := byte(1 + i%8)
			v := make([]byte, 1+rng.Intn(40))
			rng.Read(v)
			key := typedKey(i)
			mustPut(t, n, typ, key, v)
			model[nativeRec{typ, string(key)}] = v
		}
		if got, want := mustNativeRoot(t, s), referenceNativeRoot(model); got != want {
			t.Fatalf("300 records: root %x, reference %x", got, want)
		}
		i := 0
		for r := range model {
			if i%2 == 0 {
				mustDelete(t, n, r.typ, []byte(r.key))
				delete(model, r)
			}
			i++
		}
		if got, want := mustNativeRoot(t, s), referenceNativeRoot(model); got != want {
			t.Fatalf("after deleting half: root %x, reference %x", got, want)
		}
		for r := range model {
			mustDelete(t, n, r.typ, []byte(r.key))
		}
		if r := mustNativeRoot(t, s); r != EmptyRoot {
			t.Fatalf("everything deleted: root %x, want EmptyRoot", r)
		}
	})
	t.Run("backend", func(t *testing.T) {
		model := map[nativeRec][]byte{}
		rng := rand.New(rand.NewSource(32))
		for i := 0; i < 300; i++ {
			v := make([]byte, 1+rng.Intn(40))
			rng.Read(v)
			model[nativeRec{byte(1 + i%8), string(typedKey(i))}] = v
		}
		b := NewMemBackend()
		root := seedNativeBackend(t, b, model)
		if root.RootHash() != referenceNativeRoot(model) {
			t.Fatal("seeded tree disagrees with the reference")
		}
		s := openNativeOver(t, b, root)
		n := s.Native()
		if got, want := mustNativeRoot(t, s), referenceNativeRoot(model); got != want {
			t.Fatalf("seeded: root %x, reference %x", got, want)
		}
		i := 0
		for r := range model {
			switch i % 4 {
			case 0, 1:
				mustDelete(t, n, r.typ, []byte(r.key))
				delete(model, r)
			case 2:
				v := []byte(fmt.Sprintf("changed-%d", i))
				mustPut(t, n, r.typ, []byte(r.key), v)
				model[r] = v
			}
			i++
		}
		if got, want := mustNativeRoot(t, s), referenceNativeRoot(model); got != want {
			t.Fatalf("after deleting half and changing a quarter: root %x, reference %x", got, want)
		}
	})
}

func TestLocalTypesReachNoLeaf(t *testing.T) {
	s, _ := newNativeStore(t)
	n := s.Native()
	mustPut(t, n, 0x01, []byte("k"), []byte("committed"))
	before := mustNativeRoot(t, s)
	for _, typ := range []byte{NativeLocalTypeMin, 0x80, 0xFF} {
		mustPut(t, n, typ, []byte("k"), []byte{0x01})
		mustPut(t, n, typ, []byte("k2"), []byte{0x01, 0x02})
	}
	ResetTreeHashCount()
	if r := mustNativeRoot(t, s); r != before {
		t.Fatalf("local records changed the root: %x -> %x", before, r)
	}
	if c := TreeHashCount(); c != 0 {
		t.Fatalf("local records cost %d tree hashes", c)
	}
	for _, typ := range []byte{NativeLocalTypeMin, 0x80, 0xFF} {
		if v, _ := mustGet(t, n, typ, []byte("k")); !bytes.Equal(v, []byte{0x01}) {
			t.Fatalf("type %#x: Get %x", typ, v)
		}
		keys, values, err := n.Scan(typ, nil, nil, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(keys) != 2 || string(keys[0]) != "k" || string(keys[1]) != "k2" ||
			!bytes.Equal(values[1], []byte{0x01, 0x02}) {
			t.Fatalf("type %#x: Scan %q %x", typ, keys, values)
		}
	}
	// 0x3F is the last committed type and reaches a leaf.
	mustPut(t, n, NativeLocalTypeMin-1, []byte("k"), []byte{0x01})
	if r := mustNativeRoot(t, s); r == before {
		t.Fatal("type 0x3F did not reach the tree")
	}
}

func TestWriteBackToBaseIsClean(t *testing.T) {
	b := NewMemBackend()
	model := map[nativeRec][]byte{{0x01, "k"}: []byte("v"), {0x02, "other"}: []byte("o")}
	s := openNativeOver(t, b, seedNativeBackend(t, b, model))
	n := s.Native()
	before := mustNativeRoot(t, s)

	mustPut(t, n, 0x01, []byte("k"), []byte("another value"))
	mustPut(t, n, 0x01, []byte("k"), []byte("v"))
	// The same for a local record and for a delete written back.
	if err := b.Write("seed", []KV{{Key: nvKey(0x80, []byte("i")), Value: []byte{1}}}, nil); err != nil {
		t.Fatal(err)
	}
	mustDelete(t, n, 0x80, []byte("i"))
	mustPut(t, n, 0x80, []byte("i"), []byte{1})
	mustPut(t, n, 0x01, []byte("absent"), []byte("x"))
	mustDelete(t, n, 0x01, []byte("absent"))

	ResetTreeHashCount()
	if r := mustNativeRoot(t, s); r != before {
		t.Fatalf("root moved: %x -> %x", before, r)
	}
	if c := TreeHashCount(); c != 0 {
		t.Fatalf("writing back to the base cost %d tree hashes", c)
	}
	if d := n.nativeDirtyCountForTest(); d != 0 {
		t.Fatalf("%d dirty entries after writing every key back to its base", d)
	}

	// A root computed between the write and the write-back: the second
	// root costs hashes but returns to the first, and nothing is dirty.
	mustPut(t, n, 0x01, []byte("k"), []byte("third"))
	mid := mustNativeRoot(t, s)
	if mid == before {
		t.Fatal("a changed record left the root unchanged")
	}
	mustPut(t, n, 0x01, []byte("k"), []byte("v"))
	if r := mustNativeRoot(t, s); r != before {
		t.Fatalf("written back after a root: %x, want %x", r, before)
	}
	if d := n.nativeDirtyCountForTest(); d != 0 {
		t.Fatalf("%d dirty entries", d)
	}
}

func TestNativeTagsDistinctFromEVM(t *testing.T) {
	pairs := map[common.Hash]common.Hash{}
	for i := 0; i < 5; i++ {
		pairs[NativePath(0x01, []byte{byte(i)})] = NativeLeafValue(0x01, []byte{byte(i), 1})
	}
	roots := map[common.Hash]string{}
	for name, tags := range map[string]TreeTags{"storage": StorageTreeTags, "contract": ContractTreeTags, "native": NativeTreeTags} {
		r := ReferenceRoot(tags, pairs)
		if other, dup := roots[r]; dup {
			t.Fatalf("%s and %s trees give one root", name, other)
		}
		roots[r] = name
	}
	used := map[byte]string{
		StorageTreeTags.Leaf: "storage leaf", StorageTreeTags.Inner: "storage inner",
		ContractTreeTags.Leaf: "contract leaf", ContractTreeTags.Inner: "contract inner",
		RecordHashTag: "record hash", TokenHashTag: "token hash",
	}
	if len(used) != 6 {
		t.Fatalf("the EVM tags are not distinct: %v", used)
	}
	for name, tag := range map[string]byte{"native leaf": NativeTreeTags.Leaf, "native inner": NativeTreeTags.Inner, "native record": NativeRecordTag} {
		if other, dup := used[tag]; dup {
			t.Fatalf("%s tag %#x is also the %s tag", name, tag, other)
		}
		used[tag] = name
	}
	if NativeTreeTags != (TreeTags{0x06, 0x07}) || NativeRecordTag != 0x08 || NativeLocalTypeMin != 0x40 {
		t.Fatalf("native constants %v %#x %#x, want {6 7} 0x08 0x40", NativeTreeTags, NativeRecordTag, NativeLocalTypeMin)
	}
	// The definitions, literally.
	h := func(b []byte) common.Hash {
		x, err := common.CalcHashToByte(b)
		if err != nil {
			t.Fatal(err)
		}
		return common.Hash(x)
	}
	if NativePath(0x03, []byte("key")) != h([]byte("\x03key")) {
		t.Fatal("NativePath is not H(type || key)")
	}
	if NativeLeafValue(0x03, []byte("val")) != h([]byte("\x08\x03val")) {
		t.Fatal("NativeLeafValue is not H(0x08 || type || value)")
	}
	// The type byte is part of both hash inputs.
	if NativePath(0x01, []byte("a")) == NativePath(0x02, []byte("a")) {
		t.Fatal("the path ignores the type")
	}
	if NativeLeafValue(0x01, []byte("a")) == NativeLeafValue(0x02, []byte("a")) {
		t.Fatal("the leaf value ignores the type")
	}
}

// pausingBackend pauses the first backend read of key until released.
type pausingBackend struct {
	once    sync.Once
	reached chan struct{}
	release chan struct{}
}

func pauseFirstRead(b *MemBackend, key []byte) *pausingBackend {
	p := &pausingBackend{reached: make(chan struct{}), release: make(chan struct{})}
	b.SetReadHookForTest(func(k []byte) {
		if !bytes.Equal(k, key) {
			return
		}
		paused := false
		p.once.Do(func() { paused = true })
		if paused {
			close(p.reached)
			<-p.release
		}
	})
	return p
}

func TestReadCacheFencedAcrossDiscard(t *testing.T) {
	key := []byte("k")
	cases := []struct {
		name string
		// meanwhile runs while the reader is paused, and returns the value
		// the next Get must answer.
		meanwhile func(t *testing.T, s *Store, b *MemBackend) string
	}{
		{"discard after the backend moved", func(t *testing.T, s *Store, b *MemBackend) string {
			// What a persist point does to the backend, then the discard.
			if err := b.Write("move", []KV{{Key: nvKey(0x01, key), Value: []byte("new")}}, nil); err != nil {
				t.Fatal(err)
			}
			if err := s.Discard(); err != nil {
				t.Fatal(err)
			}
			return "new"
		}},
		{"put of the same key", func(t *testing.T, s *Store, b *MemBackend) string {
			mustPut(t, s.Native(), 0x01, key, []byte("put"))
			return "put"
		}},
		{"put, backend moved, discard", func(t *testing.T, s *Store, b *MemBackend) string {
			mustPut(t, s.Native(), 0x01, key, []byte("put"))
			if err := b.Write("move", []KV{{Key: nvKey(0x01, key), Value: []byte("new")}}, nil); err != nil {
				t.Fatal(err)
			}
			if err := s.Discard(); err != nil {
				t.Fatal(err)
			}
			return "new"
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, b := newNativeStore(t)
			if err := b.Write("seed", []KV{{Key: nvKey(0x01, key), Value: []byte("old")}}, nil); err != nil {
				t.Fatal(err)
			}
			p := pauseFirstRead(b, nvKey(0x01, key))
			type result struct {
				v   []byte
				err error
			}
			done := make(chan result, 1)
			go func() {
				v, _, err := s.Native().Get(0x01, key)
				done <- result{v, err}
			}()
			select {
			case <-p.reached:
			case <-time.After(10 * time.Second):
				t.Fatal("the reader never reached the backend")
			}
			want := c.meanwhile(t, s, b)
			close(p.release)
			r := <-done
			if r.err != nil {
				t.Fatal(r.err)
			}
			if string(r.v) != "old" && string(r.v) != want {
				t.Fatalf("the paused reader returned %q", r.v)
			}
			if v, _ := mustGet(t, s.Native(), 0x01, key); string(v) != want {
				t.Fatalf("next Get: %q, want %q (the paused read entered the cache)", v, want)
			}
		})
	}
}

func TestDiscardDropsNativeOverlay(t *testing.T) {
	b := NewMemBackend()
	model := map[nativeRec][]byte{{0x01, "a"}: []byte("A"), {0x05, "b"}: []byte("B"), {0x80, "c"}: []byte{1}}
	root := seedNativeBackend(t, b, model)
	s := openNativeOver(t, b, root)
	n := s.Native()
	before := mustNativeRoot(t, s)
	g0 := n.Generation()

	mustPut(t, n, 0x01, []byte("a"), []byte("changed"))
	mustDelete(t, n, 0x05, []byte("b"))
	mustDelete(t, n, 0x80, []byte("c"))
	mustPut(t, n, 0x02, []byte("new"), []byte("N"))
	mustPut(t, n, 0x81, []byte("new"), []byte{1})
	if r := mustNativeRoot(t, s); r == before {
		t.Fatal("changes left the root unchanged")
	}
	if g := n.Generation(); g != g0 {
		t.Fatalf("writes moved the generation %d -> %d", g0, g)
	}
	if err := s.Discard(); err != nil {
		t.Fatal(err)
	}
	if g := n.Generation(); g <= g0 {
		t.Fatalf("Discard did not move the generation (%d -> %d)", g0, g)
	}
	for r, v := range model {
		if got, _ := mustGet(t, n, r.typ, []byte(r.key)); !bytes.Equal(got, v) {
			t.Fatalf("%v after Discard: %x, want %x", r, got, v)
		}
	}
	for _, r := range []nativeRec{{0x02, "new"}, {0x81, "new"}} {
		if _, found := mustGet(t, n, r.typ, []byte(r.key)); found {
			t.Fatalf("%v survived Discard", r)
		}
	}
	if r := mustNativeRoot(t, s); r != before {
		t.Fatalf("root after Discard %x, want %x", r, before)
	}
	if d := n.nativeDirtyCountForTest(); d != 0 {
		t.Fatalf("%d dirty entries after Discard", d)
	}
}

func TestNativeBrokenStoreRefuses(t *testing.T) {
	s, b := newNativeStore(t)
	n := s.Native()
	mustPut(t, n, 0x01, []byte("k"), []byte("v"))
	b.FailNextWrite(database.BatchFaultBeforeWrite)
	if err := s.Persist(1, nil); err == nil {
		t.Fatal("the failed persist reported no error")
	}
	if err := n.Put(0x01, []byte("k"), []byte("w")); !errors.Is(err, ErrStoreBroken) {
		t.Fatalf("Put on a broken store: %v", err)
	}
	if err := n.Delete(0x01, []byte("k")); !errors.Is(err, ErrStoreBroken) {
		t.Fatalf("Delete on a broken store: %v", err)
	}
	if _, _, err := n.Get(0x01, []byte("k")); !errors.Is(err, ErrStoreBroken) {
		t.Fatalf("Get on a broken store: %v", err)
	}
	if _, _, err := n.Scan(0x01, nil, nil, 1); !errors.Is(err, ErrStoreBroken) {
		t.Fatalf("Scan on a broken store: %v", err)
	}
	if _, err := s.NativeRoot(); !errors.Is(err, ErrStoreBroken) {
		t.Fatalf("NativeRoot on a broken store: %v", err)
	}
}

func TestNativeReadFaults(t *testing.T) {
	// An empty stored value is a corrupted record, never "absent".
	s, b := newNativeStore(t)
	if err := b.Write("seed", []KV{{Key: nvKey(0x01, []byte("e")), Value: []byte{}}}, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Native().Get(0x01, []byte("e")); err == nil {
		t.Fatal("an empty stored value read without error")
	}
	if _, _, err := s.Native().Scan(0x01, nil, nil, 10); err == nil {
		t.Fatal("Scan over an empty stored value without error")
	}
	if err := s.Native().Put(0x01, []byte("e"), []byte("v")); err == nil {
		t.Fatal("Put over an empty stored value without error")
	}

	// A node of the native tree that does not decode fails the root; the
	// node buffer is dropped and the store stays usable.
	b2 := NewMemBackend()
	model := map[nativeRec][]byte{}
	for i := 0; i < 20; i++ {
		model[nativeRec{0x01, string(typedKey(i))}] = []byte{byte(i + 1)}
	}
	root := seedNativeBackend(t, b2, model)
	s2 := openNativeOver(t, b2, root)
	rootNodeKey := nativeNodeKey(string(NodeKeySuffix(0, common.Hash{})))
	good, found, _ := b2.GetOptional(rootNodeKey)
	if !found {
		t.Fatal("no root node")
	}
	if err := b2.Write("corrupt", []KV{{Key: rootNodeKey, Value: []byte{9}}}, nil); err != nil {
		t.Fatal(err)
	}
	mustPut(t, s2.Native(), 0x01, []byte("new"), []byte("v"))
	if _, err := s2.NativeRoot(); err == nil {
		t.Fatal("a corrupted node gave a root")
	}
	if l := len(s2.native.nodes); l != 0 {
		t.Fatalf("%d buffered nodes after a failed root", l)
	}
	if err := b2.Write("repair", []KV{{Key: rootNodeKey, Value: good}}, nil); err != nil {
		t.Fatal(err)
	}
	model[nativeRec{0x01, "new"}] = []byte("v")
	if got, want := mustNativeRoot(t, s2), referenceNativeRoot(model); got != want {
		t.Fatalf("root after the repair %x, reference %x", got, want)
	}
}

func TestNativeReadCacheBounded(t *testing.T) {
	s, b := newNativeStore(t)
	n := s.Native()
	var puts []KV
	for i := 0; i < 5; i++ {
		puts = append(puts, KV{Key: nvKey(0x01, []byte{byte(i)}), Value: []byte{byte(i + 1)}})
	}
	if err := b.Write("seed", puts, nil); err != nil {
		t.Fatal(err)
	}
	n.SetCacheSizeForTest(2)
	var reads []string
	b.SetReadHookForTest(func(k []byte) { reads = append(reads, fmt.Sprintf("%02x", k[len(k)-1])) })
	get := func(i byte) {
		t.Helper()
		v, _ := mustGet(t, n, 0x01, []byte{i})
		if !bytes.Equal(v, []byte{i + 1}) {
			t.Fatalf("key %d: %x", i, v)
		}
	}
	get(0)
	get(1)
	get(0) // cached; 0 is now the most recent
	get(2) // evicts 1
	get(0) // still cached
	get(1) // read again
	if got := fmt.Sprint(reads); got != "[00 01 02 01]" {
		t.Fatalf("backend reads %s, want [00 01 02 01]", got)
	}
	if l := n.cacheLenForTest(); l > 2 {
		t.Fatalf("cache holds %d records, bound 2", l)
	}
	// An absent key is cached as absent too.
	reads = nil
	if _, found := mustGet(t, n, 0x01, []byte{9}); found {
		t.Fatal("absent key found")
	}
	mustGet(t, n, 0x01, []byte{9})
	if len(reads) != 1 {
		t.Fatalf("absent key read %d times", len(reads))
	}
}

// TestNativeConcurrentReaders: readers (Get, Scan, Generation) run beside
// one writer (Put, Delete, NativeRoot, Discard). Under -race this checks the
// locking; every read must answer either the writer's value or the
// backend's.
func TestNativeConcurrentReaders(t *testing.T) {
	b := NewMemBackend()
	model := map[nativeRec][]byte{}
	for i := 0; i < 64; i++ {
		model[nativeRec{0x01, string(typedKey(i))}] = []byte("base")
	}
	s := openNativeOver(t, b, seedNativeBackend(t, b, model))
	n := s.Native()
	n.SetCacheSizeForTest(16)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	var failed sync.Once
	var failure string
	fail := func(msg string) { failed.Do(func() { failure = msg }) }
	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func(r int) {
			defer wg.Done()
			rng := rand.New(rand.NewSource(int64(r)))
			for {
				select {
				case <-stop:
					return
				default:
				}
				k := typedKey(rng.Intn(64))
				v, found, err := n.Get(0x01, k)
				if err != nil {
					fail(err.Error())
					return
				}
				if found && string(v) != "base" && string(v) != "written" {
					fail(fmt.Sprintf("Get %q: %q", k, v))
				}
				if _, _, err := n.Scan(0x01, k[:1], nil, 8); err != nil {
					fail(err.Error())
					return
				}
				_ = n.Generation()
			}
		}(r)
	}
	rng := rand.New(rand.NewSource(99))
	for i := 0; i < 2000; i++ {
		k := typedKey(rng.Intn(64))
		switch rng.Intn(10) {
		case 0:
			if err := s.Discard(); err != nil {
				t.Fatal(err)
			}
		case 1:
			mustDelete(t, n, 0x01, k)
		case 2:
			mustNativeRoot(t, s)
		default:
			mustPut(t, n, 0x01, k, []byte("written"))
		}
	}
	close(stop)
	wg.Wait()
	if failure != "" {
		t.Fatal(failure)
	}
}

// sortedModelKeys returns the keys of type typ in m, ascending.
func sortedModelKeys(m map[nativeRec][]byte, typ byte) []string {
	var keys []string
	for r := range m {
		if r.typ == typ {
			keys = append(keys, r.key)
		}
	}
	sort.Strings(keys)
	return keys
}

// nativeDirtyCountForTest is the number of overlay entries whose value
// differs from the backend's.
func (n *NativeSpace) nativeDirtyCountForTest() int {
	n.mu.RLock()
	defer n.mu.RUnlock()
	c := 0
	for _, e := range n.entries {
		if !equalValue(e.cur, e.base) {
			c++
		}
	}
	return c
}

// cacheLenForTest is the number of records in the read cache.
func (n *NativeSpace) cacheLenForTest() int {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return len(n.cache)
}
