package stateDB

// Stage 3F Task 2: one rewind for both key spaces - the native old values
// restored from the undo records, both roots checked, one batch; the
// read-cache fence across discard, persist and rewind; RewindTargets and
// RootAt with both roots; chunked records; the root refusing a second
// writer.

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

// rewindToBoth checks, prepares and commits a rewind to target and returns
// both roots PrepareRewind named.
func rewindToBoth(t testing.TB, s *Store, target int64) (common.Hash, common.Hash) {
	t.Helper()
	if err := s.CanRewind(target); err != nil {
		t.Fatalf("CanRewind(%d): %v", target, err)
	}
	evm, native, _, err := s.PrepareRewind(target)
	if err != nil {
		t.Fatalf("PrepareRewind(%d): %v", target, err)
	}
	if err := s.CommitRewind(target, nil); err != nil {
		t.Fatalf("CommitRewind(%d): %v", target, err)
	}
	return evm, native
}

// pointState is what a test records at a persist point.
type pointState struct {
	evm, native common.Hash
	dump        map[string][]byte // NV and NT
	model       nativeModel
}

// buildMixedChain makes the persist points 0..5 over s: committed records,
// counters (0x40) and index records (0x80..0x84) created, changed and
// deleted; point 1 changes native keys only, point 2 EVM keys only, point 3
// both; point 4 writes values back (clean entries) beside real changes;
// point 5 grows the tree.
func buildMixedChain(t *testing.T, s *Store, b Backend) map[int64]pointState {
	t.Helper()
	m := nativeModel{}
	out := map[int64]pointState{}
	record := func(h int64) {
		mustPersist(t, s, h)
		out[h] = pointState{evm: s.meta.root, native: s.NativeRootAtE(), dump: nativeDump(t, b), model: m.clone()}
	}
	n := s.Native()
	// 0
	for i := 0; i < 6; i++ {
		m.put(t, n, 0x01, fmt.Sprintf("acct%d", i), []byte(fmt.Sprintf("bal%d", i)))
	}
	m.put(t, n, 0x03, "\x01", []byte("delegated-1"))
	m.put(t, n, 0x07, "", []byte("totals-0"))
	m.put(t, n, 0x40, "acct0", []byte{1})
	m.put(t, n, 0x80, "due0", []byte{1})
	must(t, s.SetSlot(tAddr(1), tKey(1), tVal(1)))
	record(0)
	// 1: native only
	m.put(t, n, 0x01, "acct0", []byte("bal0-changed"))
	m.del(t, n, 0x01, "acct1")
	m.put(t, n, 0x01, "acct9", []byte("new"))
	m.put(t, n, 0x40, "acct0", []byte{2})
	m.del(t, n, 0x80, "due0")
	for typ := byte(0x81); typ <= 0x84; typ++ {
		m.put(t, n, typ, "ix", []byte{1})
	}
	record(1)
	// 2: EVM only
	must(t, s.SetSlot(tAddr(1), tKey(2), tVal(2)))
	must(t, s.SetNonce(tAddr(3), 1))
	record(2)
	// 3: both
	m.del(t, n, 0x01, "acct2")
	m.put(t, n, 0x03, "\x01", []byte("delegated-1b"))
	m.put(t, n, 0x07, "", []byte("totals-3"))
	m.del(t, n, 0x83, "ix")
	must(t, s.SetSlot(tAddr(1), tKey(1), common.Hash{}))
	record(3)
	// 4: written back (clean) beside changes
	m.put(t, n, 0x01, "acct3", []byte("tmp"))
	m.put(t, n, 0x01, "acct3", []byte("bal3")) // back to the stored value
	m.put(t, n, 0x02, "gone", []byte("x"))
	m.del(t, n, 0x02, "gone") // absent before and after
	m.put(t, n, 0x82, "ix2", []byte{1})
	m.del(t, n, 0x84, "ix")
	m.put(t, n, 0x40, "acct9", []byte{1})
	record(4)
	// 5: a larger tree
	for i := 0; i < 50; i++ {
		m.put(t, n, byte(1+i%6), fmt.Sprintf("bulk%02d", i), []byte{byte(i), 5})
	}
	must(t, s.SetSlot(tAddr(4), tKey(5), tVal(5)))
	record(5)
	return out
}

// requireAtPoint: the store is at h: E, both roots, NV/NT bytes, values.
func requireAtPoint(t *testing.T, s *Store, b Backend, h int64, p pointState, ctx string) {
	t.Helper()
	if s.Height() != h || s.NativeRootAtE() != p.native || mustRoot(t, s) != p.evm {
		t.Fatalf("%s: E %d native %x evm %x; want %d %x %x", ctx, s.Height(), s.NativeRootAtE(), mustRoot(t, s), h, p.native, p.evm)
	}
	requireSameDump(t, p.dump, nativeDump(t, b), ctx+": NV/NT")
	requireNative(t, s, p.model, ctx)
	if errs := CheckStore(b); len(errs) != 0 {
		t.Fatalf("%s: the checker finds %v", ctx, errs)
	}
}

// TestRewindRestoresNativeAndLocal: rewinding the six persist points one at
// a time, and jumping from the tip to each point, leaves NV and NT byte-equal
// to the dump taken at the target, both roots equal and E = target; across
// points that changed native keys only, EVM keys only, and both.
func TestRewindRestoresNativeAndLocal(t *testing.T) {
	forEachBackend(t, func(t *testing.T, outer *storeEnv) {
		env := freshEnv(t, outer)
		s := mustOpen(t, env.b)
		points := buildMixedChain(t, s, env.b)
		for h := int64(4); h >= 0; h-- {
			evm, native := rewindToBoth(t, s, h)
			if evm != points[h].evm || native != points[h].native {
				t.Fatalf("PrepareRewind(%d) named %x/%x, want %x/%x", h, evm, native, points[h].evm, points[h].native)
			}
			requireAtPoint(t, s, env.b, h, points[h], fmt.Sprintf("step to %d", h))
			requireAtPoint(t, mustOpen(t, env.b), env.b, h, points[h], fmt.Sprintf("step to %d, reopened", h))
		}
		for target := int64(0); target <= 4; target++ {
			env := freshEnv(t, outer)
			s := mustOpen(t, env.b)
			points := buildMixedChain(t, s, env.b)
			rewindToBoth(t, s, target)
			requireAtPoint(t, s, env.b, target, points[target], fmt.Sprintf("jump 5 -> %d", target))
		}
	})
}

// TestUndoChainWithChunking: one persist whose native undo values exceed
// journalChunkBytes twice is stored in three chunks; CanRewind and a
// rewind across it succeed; a missing middle chunk is refused, and the
// rewind-target walk calls it ErrJournalStructure.
func TestUndoChainWithChunking(t *testing.T) {
	build := func(t *testing.T, b Backend) (*Store, pointState) {
		s := mustOpen(t, b)
		big := func(c byte) []byte { return bytes.Repeat([]byte{c}, journalChunkBytes*9/10) }
		m := nativeModel{}
		for i := 0; i < 3; i++ {
			m.put(t, s.Native(), 0x01, fmt.Sprintf("big%d", i), big(byte('a'+i)))
		}
		m.put(t, s.Native(), 0x80, "ix", big('z')[:10])
		mustPersist(t, s, 0)
		p0 := pointState{evm: s.meta.root, native: s.NativeRootAtE(), dump: nativeDump(t, b), model: m.clone()}
		for i := 0; i < 3; i++ {
			mustPut(t, s.Native(), 0x01, []byte(fmt.Sprintf("big%d", i)), []byte{byte(i)})
		}
		mustPersist(t, s, 1)
		return s, p0
	}
	forEachBackend(t, func(t *testing.T, outer *storeEnv) {
		env := freshEnv(t, outer)
		s, p0 := build(t, env.b)
		keys, err := s.journalChunkKeys(1)
		must(t, err)
		if len(keys) != 3 {
			t.Fatalf("the record of 1 has %d chunks, want 3", len(keys))
		}
		must(t, s.CanRewind(0))
		rewindToBoth(t, s, 0)
		requireAtPoint(t, s, env.b, 0, p0, "rewound across a chunked record")

		env = freshEnv(t, outer)
		s, _ = build(t, env.b)
		tamper(t, env.b, nil, [][]byte{journalKey(1, 1)})
		if err := s.CanRewind(0); !errors.Is(err, ErrRewindRefused) {
			t.Fatalf("CanRewind across a missing middle chunk: %v", err)
		}
		w, err := s.RewindTargets()
		must(t, err)
		if _, _, err := w.Check(0); !errors.Is(err, ErrJournalStructure) || !errors.Is(err, ErrRewindRefused) {
			t.Fatalf("Check across a missing middle chunk: %v", err)
		}
	})
}

// TestRewindTargetsCheckReturnsBothRoots: the walk answers each persist
// point's evmRoot and nativeRoot.
func TestRewindTargetsCheckReturnsBothRoots(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		s := mustOpen(t, env.b)
		points := buildMixedChain(t, s, env.b)
		w, err := s.RewindTargets()
		must(t, err)
		for _, h := range []int64{5, 2, 4, 0, 3, 1} {
			evm, native, err := w.Check(h)
			if err != nil || evm != points[h].evm || native != points[h].native {
				t.Fatalf("Check(%d) = %x/%x, %v; want %x/%x", h, evm, native, err, points[h].evm, points[h].native)
			}
		}
		if points[1].native == points[2].native && points[1].evm == points[2].evm {
			t.Fatal("the chain does not change both spaces")
		}
	})
}

// TestRootAtReturnsBothRoots: RootAt answers each persist point's roots.
func TestRootAtReturnsBothRoots(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		s := mustOpen(t, env.b)
		points := buildMixedChain(t, s, env.b)
		for h := int64(0); h <= 5; h++ {
			evm, native, err := s.RootAt(h)
			if err != nil || evm != points[h].evm || native != points[h].native {
				t.Fatalf("RootAt(%d) = %x/%x, %v; want %x/%x", h, evm, native, err, points[h].evm, points[h].native)
			}
		}
	})
}

// TestRewindNativeRootMismatch: a tampered native undo value makes the
// recomputed native root differ; the error says so, names both roots, and
// nothing is written - the store is back at E.
func TestRewindNativeRootMismatch(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		s := mustOpen(t, env.b)
		points := buildMixedChain(t, s, env.b)
		j, _, err := s.readJournal(3)
		must(t, err)
		tampered := false
		for i := range j.native {
			if j.native[i].typ < NativeLocalTypeMin && j.native[i].old != nil {
				j.native[i].old = []byte("forged")
				tampered = true
				break
			}
		}
		if !tampered {
			t.Fatal("record 3 has no committed old value")
		}
		tamper(t, env.b, []KV{{Key: journalKey(3, 0), Value: encodeJournal(j)}}, nil)
		before := dumpBackend(t, env.b, nativeStorePrefixes...)
		_, _, _, err = s.PrepareRewind(2)
		var mm *RewindRootMismatchError
		if !errors.As(err, &mm) || !mm.Native || mm.Want != points[2].native {
			t.Fatalf("PrepareRewind: %v, want a native RewindRootMismatchError", err)
		}
		if !strings.Contains(err.Error(), "native") || strings.Contains(err.Error(), "evm store") {
			t.Fatalf("error text %q", err)
		}
		if err := s.CommitRewind(2, nil); err == nil {
			t.Fatal("CommitRewind after a mismatch accepted")
		}
		requireSameDump(t, before, dumpBackend(t, env.b, nativeStorePrefixes...), "native root mismatch")
		if s.Height() != 5 || mustNativeRoot(t, s) != points[5].native {
			t.Fatal("the store is not back at E after a mismatch")
		}
		mustPut(t, s.Native(), 0x01, []byte("after"), []byte{1}) // the setters work again
	})
}

// TestFailedCommitRewindLeavesNativeUntouched: a failed rewind batch breaks
// the store; before the write nothing changed in either space, after it a
// reopened store is at the target in both.
func TestFailedCommitRewindLeavesNativeUntouched(t *testing.T) {
	forEachBackend(t, func(t *testing.T, outer *storeEnv) {
		for _, f := range []database.BatchFault{database.BatchFaultBeforeWrite, database.BatchFaultAfterWrite} {
			env := freshEnv(t, outer)
			s := mustOpen(t, env.b)
			points := buildMixedChain(t, s, env.b)
			before := dumpBackend(t, env.b, nativeStorePrefixes...)
			_, _, _, err := s.PrepareRewind(1)
			must(t, err)
			ran := env.failNext(t, f)
			if err := s.CommitRewind(1, nil); !errors.Is(err, ErrStoreBroken) || !ran() {
				t.Fatalf("fault %d: %v, injected %v", f, err, ran())
			}
			if _, _, err := s.Native().Get(0x01, []byte("acct0")); !errors.Is(err, ErrStoreBroken) {
				t.Fatalf("fault %d: native Get on a broken store: %v", f, err)
			}
			re := mustOpen(t, env.b)
			if f == database.BatchFaultBeforeWrite {
				requireSameDump(t, before, dumpBackend(t, env.b, nativeStorePrefixes...), "rewind before-write fault")
				requireAtPoint(t, re, env.b, 5, points[5], "reopened after a before-write rewind fault")
			} else {
				requireAtPoint(t, re, env.b, 1, points[1], "reopened after an after-write rewind fault")
			}
		}
	})
}

// hookBackend calls beforeWrite before and afterWrite after every
// successful Write of the backend under it (a test pauses the writer
// before the batch, or between the batch and the fold).
type hookBackend struct {
	*MemBackend
	mu          sync.Mutex
	beforeWrite func(tag string)
	afterWrite  func(tag string)
}

func (h *hookBackend) Write(tag string, puts []KV, deletes [][]byte) error {
	h.mu.Lock()
	before := h.beforeWrite
	h.mu.Unlock()
	if before != nil {
		before(tag)
	}
	if err := h.MemBackend.Write(tag, puts, deletes); err != nil {
		return err
	}
	h.mu.Lock()
	hook := h.afterWrite
	h.mu.Unlock()
	if hook != nil {
		hook(tag)
	}
	return nil
}

func (h *hookBackend) setBeforeWrite(f func(tag string)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.beforeWrite = f
}

func (h *hookBackend) setAfterWrite(f func(tag string)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.afterWrite = f
}

// requireCacheCoherent: the read cache holds each key once (map and
// recency list agree), no key of the overlay, and every cached value is the
// backend's.
func requireCacheCoherent(t *testing.T, n *NativeSpace, b *MemBackend) {
	t.Helper()
	n.mu.RLock()
	defer n.mu.RUnlock()
	if n.lru.Len() != len(n.cache) {
		t.Fatalf("the read cache lists %d records for %d keys (a key cached twice)", n.lru.Len(), len(n.cache))
	}
	for el := n.lru.Front(); el != nil; el = el.Next() {
		it := el.Value.(*nativeCacheItem)
		if n.cache[it.k] != el {
			t.Fatalf("cache key %x does not name its record", it.k)
		}
		if _, ok := n.entries[it.k]; ok {
			t.Fatalf("key %x is in the overlay and the cache", it.k)
		}
		b.mu.Lock()
		v, ok := b.data[string(valueKey(it.k))]
		b.mu.Unlock()
		if ok != (it.v != nil) || !bytes.Equal(v, it.v) {
			t.Fatalf("cache key %x holds %x, the backend %x (found %v): a stale cache entry", it.k, it.v, v, ok)
		}
	}
}

// evictAll empties the read cache (as eviction under load would).
func evictAll(n *NativeSpace) {
	n.SetCacheSizeForTest(0)
	n.SetCacheSizeForTest(nativeCacheDefaultRecords)
}

// TestReadCacheFencedAcrossDiscardPersistRewind (Review Focus 6): a reader
// paused inside its backend read while the writer (a) moves the backend
// and discards, (b) puts the key, (c) puts, moves the backend and
// discards, (d) persists a change of the key, (e) rewinds the key back -
// and (f) a reader released BETWEEN Persist's backend Write and the fold,
// which must take the overlay arm of the fence. The paused reader answers
// the old or the new value, the next Get answers the new one, and the read
// cache is coherent (no key twice, none beside the overlay, no stale
// value).
func TestReadCacheFencedAcrossDiscardPersistRewind(t *testing.T) {
	key := []byte("k")
	type env struct {
		s *Store
		h *hookBackend
	}
	seedPersisted := func(t *testing.T, e env, v string) {
		mustPut(t, e.s.Native(), 0x01, key, []byte(v))
		mustPersist(t, e.s, e.s.Height()+1)
		must(t, e.s.Discard()) // the key leaves the read cache: the reader goes to the backend
	}
	cases := []struct {
		name  string
		setup func(t *testing.T, e env)
		// meanwhile runs while the reader is paused and returns the value
		// the next Get must answer.
		meanwhile func(t *testing.T, e env, release func()) string
	}{
		{"discard after the backend moved", nil, func(t *testing.T, e env, _ func()) string {
			must(t, e.h.MemBackend.Write("move", []KV{{Key: nvKey(0x01, key), Value: []byte("new")}}, nil))
			must(t, e.s.Discard())
			return "new"
		}},
		{"put of the same key", nil, func(t *testing.T, e env, _ func()) string {
			mustPut(t, e.s.Native(), 0x01, key, []byte("put"))
			return "put"
		}},
		{"put, backend moved, discard", nil, func(t *testing.T, e env, _ func()) string {
			mustPut(t, e.s.Native(), 0x01, key, []byte("put"))
			must(t, e.h.MemBackend.Write("move", []KV{{Key: nvKey(0x01, key), Value: []byte("new")}}, nil))
			must(t, e.s.Discard())
			return "new"
		}},
		{"persist changed the key", func(t *testing.T, e env) { seedPersisted(t, e, "old") },
			func(t *testing.T, e env, _ func()) string {
				mustPut(t, e.s.Native(), 0x01, key, []byte("new"))
				mustPersist(t, e.s, e.s.Height()+1)
				evictAll(e.s.Native()) // the fold's value leaves the cache: only the generation stops the paused read
				return "new"
			}},
		{"rewind restores the key", func(t *testing.T, e env) {
			seedPersisted(t, e, "restored")
			seedPersisted(t, e, "old")
		}, func(t *testing.T, e env, _ func()) string {
			rewindToBoth(t, e.s, e.s.Height()-1)
			evictAll(e.s.Native())
			return "restored"
		}},
		{"released between the persist write and the fold", func(t *testing.T, e env) { seedPersisted(t, e, "old") },
			func(t *testing.T, e env, release func()) string {
				mustPut(t, e.s.Native(), 0x01, key, []byte("new"))
				reached, resume := make(chan struct{}), make(chan struct{})
				e.h.setAfterWrite(func(tag string) {
					if tag == PersistBatchTag {
						close(reached)
						<-resume
					}
				})
				done := make(chan error, 1)
				go func() { done <- e.s.Persist(e.s.Height()+1, nil, nil) }()
				<-reached
				// The batch is written, the fold has not run: the paused
				// reader (which read "old") goes on now, and a second
				// reader reads in the window too.
				release()
				if v, _ := mustGet(t, e.s.Native(), 0x01, key); string(v) != "new" {
					t.Fatalf("a read in the window answered %q, want new", v)
				}
				close(resume)
				must(t, <-done)
				e.h.setAfterWrite(nil)
				return "new"
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := &hookBackend{MemBackend: NewMemBackend()}
			s := mustOpen(t, h)
			e := env{s, h}
			if c.setup != nil {
				c.setup(t, e)
			} else {
				must(t, h.MemBackend.Write("seed", []KV{{Key: nvKey(0x01, key), Value: []byte("old")}}, nil))
			}
			p := pauseFirstRead(h.MemBackend, nvKey(0x01, key))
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
			var once sync.Once
			release := func() {
				once.Do(func() { close(p.release) })
				r := <-done
				done <- r
			}
			want := c.meanwhile(t, e, release)
			once.Do(func() { close(p.release) })
			r := <-done
			if r.err != nil {
				t.Fatal(r.err)
			}
			if string(r.v) != "old" && string(r.v) != want {
				t.Fatalf("the paused reader returned %q", r.v)
			}
			h.MemBackend.SetReadHookForTest(nil)
			requireCacheCoherent(t, s.Native(), h.MemBackend)
			if v, _ := mustGet(t, s.Native(), 0x01, key); string(v) != want {
				t.Fatalf("next Get: %q, want %q (the paused read entered the cache)", v, want)
			}
			requireCacheCoherent(t, s.Native(), h.MemBackend)
		})
	}
}

// TestNativeRootRefusesASecondWriter (ruling R13 b): a Discard or a Put
// running while NativeRoot hashes with no lock held makes it return an
// error - not a nil dereference, not a root that lost the new write's
// stale mark - and the next NativeRoot is right.
func TestNativeRootRefusesASecondWriter(t *testing.T) {
	for _, c := range []struct {
		name      string
		meanwhile func(t *testing.T, s *Store, m nativeModel)
	}{
		{"discard", func(t *testing.T, s *Store, m nativeModel) {
			must(t, s.Discard())
			delete(m, nativeRec{0x01, "a"})
			m[nativeRec{0x01, "a"}] = []byte("A")
		}},
		{"put of another key", func(t *testing.T, s *Store, m nativeModel) {
			m.put(t, s.Native(), 0x02, "other", []byte("O"))
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := NewMemBackend()
			s := mustOpen(t, b)
			m := nativeModel{}
			for i := 0; i < 16; i++ {
				m.put(t, s.Native(), 0x01, fmt.Sprintf("k%02d", i), []byte{byte(i)})
			}
			m.put(t, s.Native(), 0x01, "a", []byte("A"))
			mustPersist(t, s, 0)
			m.put(t, s.Native(), 0x01, "a", []byte("A2"))
			// Pause the root at its first read of a stored native-tree node.
			var once sync.Once
			reached, release := make(chan struct{}), make(chan struct{})
			b.SetReadHookForTest(func(k []byte) {
				if bytes.HasPrefix(k, common.NativeNodeDBPrefix[:]) {
					once.Do(func() { close(reached); <-release })
				}
			})
			type result struct {
				root common.Hash
				err  error
			}
			done := make(chan result, 1)
			go func() {
				r, err := s.NativeRoot()
				done <- result{r, err}
			}()
			select {
			case <-reached:
			case <-time.After(10 * time.Second):
				t.Fatal("the root never read a node")
			}
			c.meanwhile(t, s, m)
			close(release)
			r := <-done
			if r.err == nil {
				t.Fatalf("NativeRoot beside a second writer returned %x, want an error", r.root)
			}
			if strings.Contains(r.err.Error(), "evm store") {
				t.Fatalf("error text %q", r.err)
			}
			b.SetReadHookForTest(nil)
			if got, want := mustNativeRoot(t, s), referenceNativeRoot(m); got != want {
				t.Fatalf("the next root %x, reference %x", got, want)
			}
		})
	}
}
