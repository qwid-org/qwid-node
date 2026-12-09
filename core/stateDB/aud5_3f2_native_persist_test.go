package stateDB

// Stage 3F Task 2: the native space in the persist batch - one Write, both
// roots in EM, the native section of the undo record, the fold into the
// read cache, failures, the pre-3F EM, the checker, retention.

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

// nativeStorePrefixes are the store's prefixes with the native ones.
var nativeStorePrefixes = append(append([][2]byte{}, allStorePrefixes...), common.NativeValueDBPrefix, common.NativeNodeDBPrefix)

// nativeDump is the NV and NT keys of b.
func nativeDump(t *testing.T, b Backend) map[string][]byte {
	t.Helper()
	return dumpBackend(t, b, common.NativeValueDBPrefix, common.NativeNodeDBPrefix)
}

// nativeModel is the native state a test expects: record -> value.
type nativeModel map[nativeRec][]byte

func (m nativeModel) clone() nativeModel {
	c := nativeModel{}
	for r, v := range m {
		c[r] = append([]byte{}, v...)
	}
	return c
}

func (m nativeModel) put(t testing.TB, n *NativeSpace, typ byte, key string, v []byte) {
	t.Helper()
	mustPut(t, n, typ, []byte(key), v)
	m[nativeRec{typ, key}] = append([]byte{}, v...)
}

func (m nativeModel) del(t testing.TB, n *NativeSpace, typ byte, key string) {
	t.Helper()
	mustDelete(t, n, typ, []byte(key))
	delete(m, nativeRec{typ, key})
}

// requireNative: every record of m reads back, no other record of the
// types m names or of extra is found, and the root equals the reference.
func requireNative(t testing.TB, s *Store, m nativeModel, ctx string) {
	t.Helper()
	n := s.Native()
	types := map[byte]bool{0x01: true, 0x02: true, 0x03: true, 0x05: true, 0x40: true, 0x80: true, 0x81: true, 0x82: true, 0x83: true, 0x84: true}
	for r := range m {
		types[r.typ] = true
	}
	for typ := range types {
		keys, values, err := n.Scan(typ, nil, nil, 1<<20)
		if err != nil {
			t.Fatalf("%s: Scan(%#x): %v", ctx, typ, err)
		}
		want := sortedModelKeys(m, typ)
		if len(keys) != len(want) {
			t.Fatalf("%s: Scan(%#x) %d records, want %d", ctx, typ, len(keys), len(want))
		}
		for i := range keys {
			if string(keys[i]) != want[i] || !bytes.Equal(values[i], m[nativeRec{typ, want[i]}]) {
				t.Fatalf("%s: Scan(%#x) item %d %x=%x", ctx, typ, i, keys[i], values[i])
			}
		}
	}
	for r, v := range m {
		if got, _ := mustGet(t, n, r.typ, []byte(r.key)); !bytes.Equal(got, v) {
			t.Fatalf("%s: %v = %x, want %x", ctx, r, got, v)
		}
	}
	if got, want := mustNativeRoot(t, s), referenceNativeRoot(m); got != want {
		t.Fatalf("%s: native root %x, reference %x", ctx, got, want)
	}
}

// writeCount counts the Writes of a recordingBackend with tag.
func writeCount(rb *recordingBackend, tag string) int {
	c := 0
	for _, w := range rb.writes {
		if w.tag == tag {
			c++
		}
	}
	return c
}

// TestPersistNativeOnlyEVMOnlyMixed: three persist points - native records
// only, EVM slots only, both. After each a fresh OpenStore over the same
// backend reads every value, both roots from EM equal the roots computed
// before the persist, and each persist was ONE Write(PersistBatchTag).
func TestPersistNativeOnlyEVMOnlyMixed(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		rb := &recordingBackend{Backend: env.b}
		s := mustOpen(t, rb)
		m := nativeModel{}
		steps := []struct {
			name string
			do   func(n *NativeSpace)
		}{
			{"native only", func(n *NativeSpace) {
				for i := 0; i < 20; i++ {
					m.put(t, n, 0x01, fmt.Sprintf("acct%02d", i), []byte{byte(i), 1})
				}
				m.put(t, n, 0x03, "\x01", []byte("delegated"))
				m.put(t, n, 0x07, "", []byte("totals"))
				m.put(t, n, 0x40, "cnt", []byte{7})
				m.put(t, n, 0x80, "idx", []byte{1})
			}},
			{"EVM only", func(n *NativeSpace) {
				must(t, s.SetSlot(tAddr(1), tKey(1), tVal(1)))
				must(t, s.SetNonce(tAddr(2), 4))
			}},
			{"both", func(n *NativeSpace) {
				m.put(t, n, 0x01, "acct03", []byte("changed"))
				m.del(t, n, 0x01, "acct04")
				m.put(t, n, 0x05, "pool", []byte("p"))
				m.del(t, n, 0x80, "idx")
				must(t, s.SetSlot(tAddr(1), tKey(2), tVal(2)))
			}},
		}
		for h, st := range steps {
			st.do(s.Native())
			evmRoot, nativeRoot := mustRoot(t, s), mustNativeRoot(t, s)
			before := writeCount(rb, PersistBatchTag)
			mustPersist(t, s, int64(h))
			if len(rb.writes) != before+1 || writeCount(rb, PersistBatchTag) != before+1 {
				t.Fatalf("%s: %d writes for one persist (%d tagged), want one tagged %q", st.name, len(rb.writes)-before, writeCount(rb, PersistBatchTag)-before, PersistBatchTag)
			}
			if s.NativeRootAtE() != nativeRoot || s.Height() != int64(h) {
				t.Fatalf("%s: E %d native root at E %x, want %x", st.name, s.Height(), s.NativeRootAtE(), nativeRoot)
			}
			re := mustOpen(t, env.b)
			if re.Height() != int64(h) || re.NativeRootAtE() != nativeRoot || re.meta.root != evmRoot {
				t.Fatalf("%s: reopened E %d, native %x evm %x; want %d %x %x", st.name, re.Height(), re.NativeRootAtE(), re.meta.root, h, nativeRoot, evmRoot)
			}
			if mustRoot(t, re) != evmRoot {
				t.Fatalf("%s: reopened EVM root differs", st.name)
			}
			requireNative(t, re, m, st.name+" (reopened)")
			requireNative(t, s, m, st.name+" (same store, after the fold)")
			if v, err := re.Slot(tAddr(1), tKey(1)); err != nil || (h >= 1 && v != tVal(1)) {
				t.Fatalf("%s: slot %x, %v", st.name, v, err)
			}
		}
	})
}

// TestPersistWritesUndoRecordWhenNothingChanged: a persist with no change
// still writes EU+h, whose native section is empty and names the native
// root before.
func TestPersistWritesUndoRecordWhenNothingChanged(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		s := mustOpen(t, env.b)
		mustPut(t, s.Native(), 0x01, []byte("a"), []byte("A"))
		mustPersist(t, s, 0)
		r0 := s.NativeRootAtE()
		if r0 == EmptyRoot {
			t.Fatal("a record left the native root empty")
		}
		j0, _, err := s.readJournal(0)
		must(t, err)
		if j0.prevNativeRoot != EmptyRoot || len(j0.native) != 1 || j0.native[0].old != nil {
			t.Fatalf("record 0: prev native root %x, %d items", j0.prevNativeRoot, len(j0.native))
		}
		mustPersist(t, s, 1)
		j, _, err := s.readJournal(1)
		must(t, err)
		if len(j.native) != 0 || j.prevNativeRoot != r0 || s.NativeRootAtE() != r0 {
			t.Fatalf("empty persist: %d native items, prev native root %x, want 0 and %x", len(j.native), j.prevNativeRoot, r0)
		}
		// The section is in the bytes: an empty one is 32 + 4 bytes at the end.
		raw := getKey(t, env.b, journalKey(1, 0))
		tail := append(append([]byte{}, r0[:]...), 0, 0, 0, 0)
		if !bytes.HasSuffix(raw, tail) {
			t.Fatalf("record 1 does not end with prevNativeRoot || u32(0): %x", raw)
		}
	})
}

// TestFailedPersistLeavesNativeUntouched: a failed batch write breaks the
// store (ErrStoreBroken on the next call of either space); before the write
// the database is unchanged in both spaces, after it a reopened store is at
// the new point in both.
func TestFailedPersistLeavesNativeUntouched(t *testing.T) {
	forEachBackend(t, func(t *testing.T, outer *storeEnv) {
		for _, f := range []database.BatchFault{database.BatchFaultBeforeWrite, database.BatchFaultAfterWrite} {
			env := freshEnv(t, outer)
			s := mustOpen(t, env.b)
			m0 := nativeModel{}
			m0.put(t, s.Native(), 0x01, "a", []byte("A"))
			m0.put(t, s.Native(), 0x02, "b", []byte("B"))
			m0.put(t, s.Native(), 0x81, "i", []byte{1})
			must(t, s.SetSlot(tAddr(1), tKey(1), tVal(1)))
			mustPersist(t, s, 0)
			r0, e0 := s.NativeRootAtE(), mustRoot(t, s)

			m1 := m0.clone()
			m1.put(t, s.Native(), 0x01, "a", []byte("A2"))
			m1.del(t, s.Native(), 0x02, "b")
			m1.put(t, s.Native(), 0x03, "c", []byte("C"))
			m1.del(t, s.Native(), 0x81, "i")
			must(t, s.SetSlot(tAddr(1), tKey(1), tVal(2)))
			r1, e1 := mustNativeRoot(t, s), mustRoot(t, s)
			before := dumpBackend(t, env.b, nativeStorePrefixes...)

			ran := env.failNext(t, f)
			if err := s.Persist(1, nil, nil); !errors.Is(err, ErrStoreBroken) || !ran() {
				t.Fatalf("fault %d: %v, injected %v", f, err, ran())
			}
			if _, _, err := s.Native().Get(0x01, []byte("a")); !errors.Is(err, ErrStoreBroken) {
				t.Fatalf("fault %d: native Get on a broken store: %v", f, err)
			}
			if err := s.Native().Put(0x01, []byte("a"), []byte("x")); !errors.Is(err, ErrStoreBroken) {
				t.Fatalf("fault %d: native Put on a broken store: %v", f, err)
			}
			if err := s.Persist(1, nil, nil); !errors.Is(err, ErrStoreBroken) {
				t.Fatalf("fault %d: Persist on a broken store: %v", f, err)
			}
			re := mustOpen(t, env.b)
			if f == database.BatchFaultBeforeWrite {
				requireSameDump(t, before, dumpBackend(t, env.b, nativeStorePrefixes...), "before-write fault")
				if re.Height() != 0 || re.NativeRootAtE() != r0 || mustRoot(t, re) != e0 {
					t.Fatal("reopened after a before-write fault: not at the old point")
				}
				requireNative(t, re, m0, "reopened at the old point")
			} else {
				if re.Height() != 1 || re.NativeRootAtE() != r1 || mustRoot(t, re) != e1 {
					t.Fatal("reopened after an after-write fault: not at the new point")
				}
				requireNative(t, re, m1, "reopened at the new point")
			}
		}
	})
}

// TestExtraDeletesAndPutsOrder: extraDeletes are applied in the batch, and
// the batch's last key is the last extraPuts key (the SC marker).
func TestExtraDeletesAndPutsOrder(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		putRaw(t, env.b, []byte("NWgone1"), []byte{1})
		putRaw(t, env.b, []byte("NWgone2"), []byte{2})
		rb := &recordingBackend{Backend: env.b}
		s := mustOpen(t, rb)
		mustPut(t, s.Native(), 0x01, []byte("a"), []byte("A"))
		must(t, s.SetSlot(tAddr(1), tKey(1), tVal(1)))
		extra := []KV{{Key: []byte("NWnew"), Value: []byte{9}}, {Key: []byte("SCmarker"), Value: []byte{7}}}
		must(t, s.Persist(0, extra, [][]byte{[]byte("NWgone1"), []byte("NWgone2")}))
		w := rb.writes[len(rb.writes)-1]
		if last := w.puts[len(w.puts)-1]; !bytes.Equal(last.Key, []byte("SCmarker")) {
			t.Fatalf("the batch's last key is %q, want the SC marker", last.Key)
		}
		if prev := w.puts[len(w.puts)-2]; !bytes.Equal(prev.Key, []byte("NWnew")) {
			t.Fatalf("the extra puts are not last in order: %q", prev.Key)
		}
		for _, k := range []string{"NWgone1", "NWgone2"} {
			if _, found, err := env.b.GetOptional([]byte(k)); err != nil || found {
				t.Fatalf("%s survived the persist (found %v, %v)", k, found, err)
			}
		}
		if !w.has(nvKey(0x01, []byte("a"))) {
			t.Fatal("the NV key is not in the persist batch")
		}
	})
}

// TestOldMetaRecordRefused: an EM value of the 2D layout (no native fields)
// stops OpenStore with the stage 3F text.
func TestOldMetaRecordRefused(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		s := mustOpen(t, env.b)
		must(t, s.SetSlot(tAddr(1), tKey(1), tVal(1)))
		mustPersist(t, s, 0)
		m := s.meta
		old := appendU64(nil, uint64(m.height))
		old = append(old, m.root[:]...)
		old = appendU64(old, uint64(m.floor))
		old = append(old, m.contract.Encode()...)
		tamper(t, env.b, []KV{{Key: metaKey(), Value: old}}, nil)
		_, err := OpenStore(env.b)
		const want = "the EVM/native state meta record is from before stage 3F: this database cannot be used - delete the blockchain database and resync"
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("OpenStore over a 2D EM: %v, want %q", err, want)
		}
	})
}

// TestMetaRoundTripsNativeFields: EM carries the native root and its
// reference; a reference that does not match the root is refused.
func TestMetaRoundTripsNativeFields(t *testing.T) {
	ref := Ref{Kind: RefInner, Hash: common.Hash{7}}
	m := storeMeta{height: 4, floor: 1, nativeRoot: ref.Hash, native: ref}
	got, err := decodeMeta(encodeMeta(m))
	if err != nil || got != m {
		t.Fatalf("round trip: %+v, %v", got, err)
	}
	m.nativeRoot[0] ^= 1
	if _, err := decodeMeta(encodeMeta(m)); err == nil {
		t.Fatal("a native root that its reference does not give was accepted")
	}
}

// TestCheckStoreAcceptsEmptyNativeSpace: three persists of EVM changes
// only; the checker finds nothing.
func TestCheckStoreAcceptsEmptyNativeSpace(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		s := mustOpen(t, env.b)
		for h := int64(0); h < 3; h++ {
			retentionStep(t, s, h)
			mustPersist(t, s, h)
		}
		if errs := CheckStore(env.b); len(errs) != 0 {
			t.Fatalf("the checker finds %v", errs)
		}
	})
}

// TestCheckStoreNativeMinimal: a store holding native records (both classes,
// a deep tree) and NW keys passes the checker; a tampered NV value, an
// empty one, a tampered undo item and an NT key of an empty tree are each
// reported naming their key; native keys without EM are reported.
func TestCheckStoreNativeMinimal(t *testing.T) {
	build := func(t *testing.T, env *storeEnv) *Store {
		s := mustOpen(t, env.b)
		for h := int64(0); h < 4; h++ {
			n := s.Native()
			for i := 0; i < 30; i++ {
				mustPut(t, n, byte(1+i%5), []byte(fmt.Sprintf("k%02d", i)), []byte(fmt.Sprintf("v%d-%d", h, i%(int(h)+2))))
			}
			mustPut(t, n, 0x40, []byte(fmt.Sprintf("c%d", h)), []byte{byte(h + 1)})
			if h == 2 {
				mustDelete(t, n, 0x02, []byte("k01"))
			}
			retentionStep(t, s, h)
			must(t, s.Persist(h, []KV{{Key: append(append([]byte{}, common.NativeViewDBPrefix[:]...), byte(h)), Value: []byte{1}}}, nil))
		}
		return s
	}
	forEachBackend(t, func(t *testing.T, outer *storeEnv) {
		env := freshEnv(t, outer)
		build(t, env)
		if errs := CheckStore(env.b); len(errs) != 0 {
			t.Fatalf("a sound store with native records: %v", errs)
		}
		for _, c := range []struct {
			name   string
			tamper func(t *testing.T, b Backend) []byte
		}{
			{"NV value changed", func(t *testing.T, b Backend) []byte {
				k := nvKey(0x03, []byte("k02"))
				tamper(t, b, []KV{{Key: k, Value: []byte("forged")}}, nil)
				return k
			}},
			{"NV value empty", func(t *testing.T, b Backend) []byte {
				k := nvKey(0x01, []byte("k05"))
				tamper(t, b, []KV{{Key: k, Value: []byte{}}}, nil)
				return k
			}},
			{"undo item changed", func(t *testing.T, b Backend) []byte {
				s := mustOpen(t, b)
				j, _, err := s.readJournal(2)
				must(t, err)
				for i := range j.native {
					if j.native[i].typ < NativeLocalTypeMin && j.native[i].old != nil {
						j.native[i].old = []byte("forged")
						break
					}
				}
				tamper(t, b, []KV{{Key: journalKey(2, 0), Value: encodeJournal(j)}}, nil)
				return journalKey(2, 0)
			}},
		} {
			t.Run(c.name, func(t *testing.T) {
				env := freshEnv(t, outer)
				build(t, env)
				key := c.tamper(t, env.b)
				requireOneError(t, CheckStore(env.b), c.name, key)
			})
		}
		t.Run("NT key of an empty native tree", func(t *testing.T) {
			env := freshEnv(t, outer)
			s := mustOpen(t, env.b)
			retentionStep(t, s, 0)
			mustPersist(t, s, 0)
			k := nativeNodeKey(string(NodeKeySuffix(0, common.Hash{})))
			tamper(t, env.b, []KV{{Key: k, Value: encodeNode(Ref{}, Ref{})}}, nil)
			requireOneError(t, CheckStore(env.b), "stray NT", k)
		})
		t.Run("native keys without EM", func(t *testing.T) {
			env := freshEnv(t, outer)
			k := nvKey(0x01, []byte("a"))
			tamper(t, env.b, []KV{{Key: k, Value: []byte("A")}}, nil)
			requireOneError(t, CheckStore(env.b), "NV without EM", metaKey())
		})
	})
}

// TestJournalPruningNativeOnly: retention with records that change native
// keys only - the floor moves, at most JournalPrunePerPersist records leave
// per persist, a rewind to F restores the native state of F, and the
// checker finds nothing.
func TestJournalPruningNativeOnly(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		const window = 10
		withRetention(t, window)
		s := mustOpen(t, env.b)
		m := nativeModel{}
		models := map[int64]nativeModel{}
		for h := int64(0); h <= 40; h++ {
			n := s.Native()
			m.put(t, n, 0x01, fmt.Sprintf("a%d", h%7), []byte(fmt.Sprintf("v%d", h)))
			m.put(t, n, 0x84, fmt.Sprintf("p%d", h), []byte{1})
			if h >= 3 {
				m.del(t, n, 0x84, fmt.Sprintf("p%d", h-3))
			}
			before := journalHeights(t, env.b)
			mustPersist(t, s, h)
			after := journalHeights(t, env.b)
			if gone := len(before) + 1 - len(after); gone > JournalPrunePerPersist {
				t.Fatalf("persist %d removed %d records", h, gone)
			}
			models[h] = m.clone()
		}
		if f := s.JournalFloor(); f != 40-window {
			t.Fatalf("floor %d, want %d", f, 40-window)
		}
		requireFloorConsistent(t, s, env.b, "native-only retention")
		f := s.JournalFloor()
		rewindToBoth(t, s, f)
		requireNative(t, s, models[f], "rewound to F")
		requireNative(t, mustOpen(t, env.b), models[f], "reopened at F")
	})
}

// TestNativePutRefusedWhileRewindPending: a prepared rewind refuses native
// Put and Delete (as the EVM setters); CommitRewind and Discard end it.
func TestNativePutRefusedWhileRewindPending(t *testing.T) {
	s, _ := newNativeStore(t)
	mustPut(t, s.Native(), 0x01, []byte("a"), []byte("A"))
	mustPersist(t, s, 0)
	mustPut(t, s.Native(), 0x01, []byte("a"), []byte("B"))
	mustPersist(t, s, 1)
	for _, end := range []string{"discard", "commit"} {
		if _, _, _, err := s.PrepareRewind(0); err != nil {
			t.Fatal(err)
		}
		if err := s.Native().Put(0x01, []byte("a"), []byte("x")); !errors.Is(err, errNativeRewindPending) {
			t.Fatalf("Put during a prepared rewind: %v", err)
		}
		if err := s.Native().Delete(0x02, []byte("z")); !errors.Is(err, errNativeRewindPending) {
			t.Fatalf("Delete during a prepared rewind: %v", err)
		}
		if err := s.Native().Put(0x01, []byte("a"), []byte("x")); err != nil && strings.Contains(err.Error(), "evm store") {
			t.Fatalf("a native error names the EVM store: %v", err)
		}
		if v, _ := mustGet(t, s.Native(), 0x01, []byte("a")); string(v) != "A" {
			t.Fatalf("prepared rewind reads %q, want the target's A", v)
		}
		if end == "discard" {
			must(t, s.Discard())
		} else {
			must(t, s.CommitRewind(0, nil))
		}
		mustPut(t, s.Native(), 0x02, []byte("z"), []byte("Z"))
		mustDelete(t, s.Native(), 0x02, []byte("z"))
	}
}

// TestStatsCountNative: Stats counts the native overlay, its dirty records,
// buffered nodes and cached reads.
func TestStatsCountNative(t *testing.T) {
	s, _ := newNativeStore(t)
	n := s.Native()
	for i := 0; i < 5; i++ {
		mustPut(t, n, 0x01, []byte{byte(i)}, []byte{1})
	}
	mustPut(t, n, 0x02, []byte("x"), []byte{1})
	mustDelete(t, n, 0x02, []byte("x")) // clean: absent before and after
	mustNativeRoot(t, s)
	st := s.Stats()
	if st.NativeEntries != 6 || st.NativeDirty != 5 || st.NativeNodes == 0 || st.NativeCached != 0 {
		t.Fatalf("stats %+v", st)
	}
	mustPersist(t, s, 0)
	st = s.Stats()
	if st.NativeEntries != 0 || st.NativeDirty != 0 || st.NativeNodes != 0 || st.NativeCached != 6 {
		t.Fatalf("stats after the persist fold %+v", st)
	}
}

// TestNativeErrorTextsSayNative: errors about native keys never say "evm
// store:" - a corrupted NT node read by the root, a rewind refusal of a
// native setter, a native root mismatch.
func TestNativeErrorTextsSayNative(t *testing.T) {
	b := NewMemBackend()
	s := mustOpen(t, b)
	for i := 0; i < 8; i++ {
		mustPut(t, s.Native(), 0x01, []byte{byte(i)}, []byte{byte(i), 1})
	}
	mustPersist(t, s, 0)
	var nodeKey []byte
	for k := range b.Dump(common.NativeNodeDBPrefix) {
		nodeKey = []byte(k)
		break
	}
	if nodeKey == nil {
		t.Fatal("no NT node stored")
	}
	tamper(t, b, []KV{{Key: nodeKey, Value: []byte{9, 9}}}, nil)
	s = mustOpen(t, b)
	for i := 0; i < 8; i++ {
		mustPut(t, s.Native(), 0x01, []byte{byte(i)}, []byte{byte(i), 2})
	}
	_, err := s.NativeRoot()
	if err == nil || strings.Contains(err.Error(), "evm store") || !strings.Contains(err.Error(), "native store") {
		t.Fatalf("a corrupted NT node: %v", err)
	}
}
