package stateDB

// Task 2 follow-up (review I1, M1-M3, P1-P3).

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
)

// TestFoldOnlyAfterTheBatchIsWritten (review I1): with the writer paused
// just BEFORE the backend Write of a persist point or a rewind, the overlay
// still answers the changed key - also with the read cache emptied - and
// after the write the cache is coherent and the next Get is right. A fold
// moved before the Write would have dropped the overlay: the reader then
// reads the backend's old value (and may cache it).
func TestFoldOnlyAfterTheBatchIsWritten(t *testing.T) {
	key := []byte("k")
	for _, c := range []struct {
		name string
		tag  string
		// prepare leaves the overlay holding want for key and returns the
		// operation that writes the batch.
		prepare func(t *testing.T, s *Store) (want string, op func() error)
	}{
		{"persist", PersistBatchTag, func(t *testing.T, s *Store) (string, func() error) {
			mustPut(t, s.Native(), 0x01, key, []byte("old"))
			mustPersist(t, s, 0)
			mustPut(t, s.Native(), 0x01, key, []byte("new"))
			return "new", func() error { return s.Persist(1, nil, nil) }
		}},
		{"commit rewind", RewindBatchTag, func(t *testing.T, s *Store) (string, func() error) {
			mustPut(t, s.Native(), 0x01, key, []byte("restored"))
			mustPersist(t, s, 0)
			mustPut(t, s.Native(), 0x01, key, []byte("old"))
			mustPersist(t, s, 1)
			if _, _, _, err := s.PrepareRewind(0); err != nil {
				t.Fatal(err)
			}
			return "restored", func() error { return s.CommitRewind(0, nil) }
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := &hookBackend{MemBackend: NewMemBackend()}
			s := mustOpen(t, h)
			want, op := c.prepare(t, s)
			reached, resume := make(chan struct{}), make(chan struct{})
			h.setBeforeWrite(func(tag string) {
				if tag == c.tag {
					close(reached)
					<-resume
				}
			})
			done := make(chan error, 1)
			go func() { done <- op() }()
			select {
			case <-reached:
			case <-time.After(10 * time.Second):
				t.Fatal("the writer never reached the backend write")
			}
			evictAll(s.Native())
			if v, _ := mustGet(t, s.Native(), 0x01, key); string(v) != want {
				t.Fatalf("a read before the batch was written answered %q, want %q (the overlay was folded before the write)", v, want)
			}
			close(resume)
			must(t, <-done)
			h.setBeforeWrite(nil)
			requireCacheCoherent(t, s.Native(), h.MemBackend)
			if v, _ := mustGet(t, s.Native(), 0x01, key); string(v) != want {
				t.Fatalf("next Get: %q, want %q", v, want)
			}
			requireCacheCoherent(t, s.Native(), h.MemBackend)
		})
	}
}

// pauseNativeRoot starts NativeRoot in a goroutine and returns once it is
// paused at its first read of a stored native-tree node.
func pauseNativeRoot(t *testing.T, b *MemBackend, s *Store) (release func(), result func() (common.Hash, error)) {
	t.Helper()
	var first atomic.Bool
	reached, rel := make(chan struct{}), make(chan struct{})
	b.SetReadHookForTest(func(k []byte) {
		// Only the first node read pauses; later ones (of a second call)
		// go on.
		if bytes.HasPrefix(k, common.NativeNodeDBPrefix[:]) && first.CompareAndSwap(false, true) {
			close(reached)
			<-rel
		}
	})
	type res struct {
		root common.Hash
		err  error
	}
	done := make(chan res, 1)
	go func() {
		r, err := s.NativeRoot()
		done <- res{r, err}
	}()
	select {
	case <-reached:
	case <-time.After(10 * time.Second):
		t.Fatal("the root never read a node")
	}
	return func() { close(rel) }, func() (common.Hash, error) {
		r := <-done
		b.SetReadHookForTest(nil)
		return r.root, r.err
	}
}

// seededRootStore: a persisted native tree and one changed record, so the
// next NativeRoot reads stored nodes.
func seededRootStore(t *testing.T) (*MemBackend, *Store, nativeModel) {
	b := NewMemBackend()
	s := mustOpen(t, b)
	m := nativeModel{}
	for i := 0; i < 16; i++ {
		m.put(t, s.Native(), 0x01, fmt.Sprintf("k%02d", i), []byte{byte(i)})
	}
	mustPersist(t, s, 0)
	m.put(t, s.Native(), 0x01, "k03", []byte("changed"))
	return b, s, m
}

// TestSecondNativeRootRefused (review M1): a NativeRoot while another one
// hashes is refused at once as a second writer (two hashing calls would
// write the node buffer together); the first one finishes with the right
// root.
func TestSecondNativeRootRefused(t *testing.T) {
	b, s, m := seededRootStore(t)
	release, result := pauseNativeRoot(t, b, s)
	_, err := s.NativeRoot()
	if err == nil || !strings.Contains(err.Error(), "second writer") || strings.Contains(err.Error(), "evm store") {
		t.Fatalf("a second NativeRoot while one hashes: %v, want the second-writer error", err)
	}
	release()
	r, err := result()
	if err != nil {
		t.Fatalf("the first NativeRoot: %v", err)
	}
	if want := referenceNativeRoot(m); r != want {
		t.Fatalf("the first NativeRoot %x, reference %x", r, want)
	}
	if got := mustNativeRoot(t, s); got != referenceNativeRoot(m) {
		t.Fatalf("a later NativeRoot %x", got)
	}
}

// TestStatsBesideNativeRoot (review M2, meaningful under -race): Stats
// runs beside the writer while NativeRoot fills the node buffer.
func TestStatsBesideNativeRoot(t *testing.T) {
	s := mustOpen(t, NewMemBackend())
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				_ = s.Stats()
			}
		}
	}()
	for round := 0; round < 20; round++ {
		for i := 0; i < 64; i++ {
			mustPut(t, s.Native(), 0x01, []byte(fmt.Sprintf("r%d-%d", round, i)), []byte{1})
		}
		mustNativeRoot(t, s)
	}
	close(stop)
	wg.Wait()
	if st := s.Stats(); st.NativeNodes == 0 {
		t.Fatalf("Stats counts no native node after %d records: %+v", 20*64, st)
	}
	mustPersist(t, s, 0)
	if st := s.Stats(); st.NativeNodes != 0 {
		t.Fatalf("Stats counts %d native nodes after the persist point", st.NativeNodes)
	}
}

// TestIndexPrioritiesSeededPerSpace (review M3): the treap's priorities do
// not repeat a fixed sequence, so who chooses the insertion order cannot
// choose the tree's shape.
func TestIndexPrioritiesSeededPerSpace(t *testing.T) {
	seen := map[uint64]bool{}
	for i := 0; i < 8; i++ {
		var x nativeIndex
		x.insert("a")
		if seen[x.root.pri] {
			t.Fatalf("two fresh indexes gave key a the priority %#x", x.root.pri)
		}
		seen[x.root.pri] = true
	}
}

// TestStateAccountNativeForwarders (review P1): blocks.State reaches the
// native space through the StateAccount.
func TestStateAccountNativeForwarders(t *testing.T) {
	sa, err := OpenStateDB(NewMemBackend())
	must(t, err)
	if sa.Native() == nil || sa.Native() != sa.store.Native() {
		t.Fatal("StateAccount.Native is not the store's native space")
	}
	m := nativeModel{}
	m.put(t, sa.Native(), 0x01, "a", []byte("A"))
	r, err := sa.NativeRoot()
	must(t, err)
	if r != referenceNativeRoot(m) {
		t.Fatalf("StateAccount.NativeRoot %x", r)
	}
	if sa.NativeRootAtE() != EmptyRoot {
		t.Fatalf("NativeRootAtE before a persist point: %x", sa.NativeRootAtE())
	}
	must(t, sa.Persist(0, nil, nil))
	if sa.NativeRootAtE() != r {
		t.Fatalf("NativeRootAtE %x, want %x", sa.NativeRootAtE(), r)
	}
	var none StateAccount
	if none.Native() != nil || none.NativeRootAtE() != (common.Hash{}) {
		t.Fatal("an unopened StateAccount answers a native space")
	}
	if _, err := none.NativeRoot(); err == nil {
		t.Fatal("NativeRoot of an unopened StateAccount answered")
	}
}

// errorClass names which sentinel an error wraps.
func errorClass(err error) string {
	var c []string
	if errors.Is(err, ErrNativeCallerBug) {
		c = append(c, "caller bug")
	}
	if errors.Is(err, ErrNativeReadFault) {
		c = append(c, "read fault")
	}
	if errors.Is(err, ErrStoreBroken) {
		c = append(c, "broken")
	}
	if err == nil {
		return "nil"
	}
	if len(c) == 0 {
		return "unclassified"
	}
	return strings.Join(c, "+")
}

// TestNativeErrorClasses (review P2): every refusal of Put, Delete, Get
// and Scan wraps exactly one of ErrNativeCallerBug, ErrNativeReadFault and
// ErrStoreBroken.
func TestNativeErrorClasses(t *testing.T) {
	long := bytes.Repeat([]byte{1}, maxNativeKeyBytes+1)
	pending := func(t *testing.T) *Store {
		s := mustOpen(t, NewMemBackend())
		mustPut(t, s.Native(), 0x01, []byte("a"), []byte("A"))
		mustPersist(t, s, 0)
		mustPut(t, s.Native(), 0x01, []byte("a"), []byte("B"))
		mustPersist(t, s, 1)
		if _, _, _, err := s.PrepareRewind(0); err != nil {
			t.Fatal(err)
		}
		return s
	}
	readFault := func(t *testing.T) *Store {
		return mustOpen(t, &faultyBackend{Backend: NewMemBackend(), prefix: common.NativeValueDBPrefix[:], n: 1})
	}
	listFault := func(t *testing.T) *Store {
		return mustOpen(t, &faultyBackend{Backend: NewMemBackend(), failKeys: true})
	}
	emptyStored := func(t *testing.T) *Store {
		b := NewMemBackend()
		b.mu.Lock()
		b.data[string(nvKey(0x01, []byte("a")))] = []byte{}
		b.mu.Unlock()
		return mustOpen(t, b)
	}
	broken := func(t *testing.T) *Store {
		s := mustOpen(t, NewMemBackend())
		_ = s.breakWith(errors.New("injected"))
		return s
	}
	plain := func(t *testing.T) *Store { return mustOpen(t, NewMemBackend()) }
	scan := func(n *NativeSpace, typ byte) error { _, _, err := n.Scan(typ, nil, nil, 10); return err }
	get := func(n *NativeSpace, typ byte, k []byte) error { _, _, err := n.Get(typ, k); return err }
	for _, c := range []struct {
		name string
		open func(t *testing.T) *Store
		call func(n *NativeSpace) error
		want string
	}{
		{"Put type 0", plain, func(n *NativeSpace) error { return n.Put(0, []byte("a"), []byte("A")) }, "caller bug"},
		{"Put empty value", plain, func(n *NativeSpace) error { return n.Put(1, []byte("a"), nil) }, "caller bug"},
		{"Put long key", plain, func(n *NativeSpace) error { return n.Put(1, long, []byte("A")) }, "caller bug"},
		{"Put while a rewind is prepared", pending, func(n *NativeSpace) error { return n.Put(1, []byte("a"), []byte("C")) }, "caller bug"},
		{"Delete type 0", plain, func(n *NativeSpace) error { return n.Delete(0, []byte("a")) }, "caller bug"},
		{"Delete long key", plain, func(n *NativeSpace) error { return n.Delete(1, long) }, "caller bug"},
		{"Delete while a rewind is prepared", pending, func(n *NativeSpace) error { return n.Delete(1, []byte("a")) }, "caller bug"},
		{"Get type 0", plain, func(n *NativeSpace) error { return get(n, 0, []byte("a")) }, "caller bug"},
		{"Scan type 0", plain, func(n *NativeSpace) error { return scan(n, 0) }, "caller bug"},
		{"Get read fault", readFault, func(n *NativeSpace) error { return get(n, 1, []byte("a")) }, "read fault"},
		{"Put read fault", readFault, func(n *NativeSpace) error { return n.Put(1, []byte("a"), []byte("A")) }, "read fault"},
		{"Delete read fault", readFault, func(n *NativeSpace) error { return n.Delete(1, []byte("a")) }, "read fault"},
		{"Scan listing fault", listFault, func(n *NativeSpace) error { return scan(n, 1) }, "read fault"},
		{"Get empty stored value", emptyStored, func(n *NativeSpace) error { return get(n, 1, []byte("a")) }, "read fault"},
		{"Scan empty stored value", emptyStored, func(n *NativeSpace) error { return scan(n, 1) }, "read fault"},
		{"Put broken", broken, func(n *NativeSpace) error { return n.Put(1, []byte("a"), []byte("A")) }, "broken"},
		{"Delete broken", broken, func(n *NativeSpace) error { return n.Delete(1, []byte("a")) }, "broken"},
		{"Get broken", broken, func(n *NativeSpace) error { return get(n, 1, []byte("a")) }, "broken"},
		{"Scan broken", broken, func(n *NativeSpace) error { return scan(n, 1) }, "broken"},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := c.call(c.open(t).Native())
			if got := errorClass(err); got != c.want {
				t.Fatalf("%v: class %q, want %q", err, got, c.want)
			}
			if strings.Contains(err.Error(), "evm store:") && c.want != "broken" {
				t.Fatalf("a native error names the EVM store: %v", err)
			}
		})
	}
}

// TestNativeChangesAgainstModel (review P3): Changes lists exactly the
// records whose value differs from the last persist point's, sorted by
// (type, key), with old and new values (nil: absent), and disturbs
// nothing: the overlay, the stale set and the next root are unchanged.
func TestNativeChangesAgainstModel(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	s := mustOpen(t, NewMemBackend())
	n := s.Native()
	base, cur := nativeModel{}, nativeModel{}
	types := []byte{0x01, 0x02, 0x40, 0x80}
	keyOf := func() (byte, string) { return types[rng.Intn(len(types))], fmt.Sprintf("k%d", rng.Intn(24)) }
	for step := 0; step < 600; step++ {
		typ, k := keyOf()
		switch r := rng.Intn(10); {
		case r < 5:
			cur.put(t, n, typ, k, []byte{byte(rng.Intn(3))})
		case r < 7:
			cur.del(t, n, typ, k)
		case r < 8: // write back to the persisted value
			if v, ok := base[nativeRec{typ, k}]; ok {
				cur.put(t, n, typ, k, v)
			} else {
				cur.del(t, n, typ, k)
			}
		case r < 9:
			mustNativeRoot(t, s)
		default:
			if rng.Intn(4) == 0 {
				mustPersist(t, s, s.Height()+1)
				base = cur.clone()
			}
		}
		var want []NativeChange
		recs := map[nativeRec]bool{}
		for r := range base {
			recs[r] = true
		}
		for r := range cur {
			recs[r] = true
		}
		for r := range recs {
			o, oOK := base[r]
			v, vOK := cur[r]
			if oOK == vOK && bytes.Equal(o, v) {
				continue
			}
			c := NativeChange{Type: r.typ, Key: []byte(r.key)}
			if oOK {
				c.Old = o
			}
			if vOK {
				c.New = v
			}
			want = append(want, c)
		}
		sort.Slice(want, func(i, j int) bool {
			return mapKey(want[i].Type, want[i].Key) < mapKey(want[j].Type, want[j].Key)
		})
		n.mu.RLock()
		entries, stale, version, gen := len(n.entries), len(n.stale), n.version, n.generation
		n.mu.RUnlock()
		got := n.Changes()
		n.mu.RLock()
		same := entries == len(n.entries) && stale == len(n.stale) && version == n.version && gen == n.generation
		n.mu.RUnlock()
		if !same {
			t.Fatalf("step %d: Changes disturbed the overlay", step)
		}
		if len(got) != len(want) {
			t.Fatalf("step %d: %d changes, want %d", step, len(got), len(want))
		}
		for i := range want {
			g, w := got[i], want[i]
			if g.Type != w.Type || !bytes.Equal(g.Key, w.Key) || (g.Old == nil) != (w.Old == nil) || !bytes.Equal(g.Old, w.Old) ||
				(g.New == nil) != (w.New == nil) || !bytes.Equal(g.New, w.New) {
				t.Fatalf("step %d change %d: %+v, want %+v", step, i, g, w)
			}
		}
		if len(got) > 0 {
			got[0].Key[0] ^= 0xFF // the caller's copies
			if g2 := n.Changes(); !bytes.Equal(g2[0].Key, want[0].Key) {
				t.Fatalf("step %d: Changes returned the overlay's own bytes", step)
			}
		}
	}
	if got := mustNativeRoot(t, s); got != referenceNativeRoot(cur) {
		t.Fatalf("root after the walk %x, reference %x", got, referenceNativeRoot(cur))
	}
}
