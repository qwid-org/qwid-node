package stateDB

import (
	"bytes"
	"errors"
	"fmt"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

// recordingBackend records every Write that reaches the backend.
type recordingBackend struct {
	Backend
	writes []recordedWrite
}

type recordedWrite struct {
	tag     string
	puts    []KV
	deletes [][]byte
}

func (r *recordingBackend) Write(tag string, puts []KV, deletes [][]byte) error {
	r.writes = append(r.writes, recordedWrite{tag, puts, deletes})
	return r.Backend.Write(tag, puts, deletes)
}

func (w recordedWrite) has(key []byte) bool {
	for _, kv := range w.puts {
		if bytes.Equal(kv.Key, key) {
			return true
		}
	}
	return false
}

// TestPersistWritesOneBatch (T5 premise): a persist point is exactly one
// Write carrying the meta key, the journal record and the caller's extra.
func TestPersistWritesOneBatch(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		rb := &recordingBackend{Backend: env.b}
		s := mustOpen(t, rb)
		must(t, s.SetSlot(tAddr(1), tKey(1), tVal(1)))
		must(t, s.SetNonce(tAddr(2), 3))
		extra := []KV{{Key: []byte("SCextra-0"), Value: []byte{1, 2, 3}}}
		must(t, s.Persist(0, extra, nil))
		if len(rb.writes) != 1 {
			t.Fatalf("%d writes for one persist, want 1", len(rb.writes))
		}
		w := rb.writes[0]
		if w.tag != PersistBatchTag {
			t.Fatalf("tag %q, want %q", w.tag, PersistBatchTag)
		}
		a1, k1 := tAddr(1), tKey(1)
		slotKey := append(append(append([]byte{}, common.EVMSlotDBPrefix[:]...), a1[:]...), k1[:]...)
		for name, k := range map[string][]byte{"EM": metaKey(), "EU": journalKey(0, 0), "extra": extra[0].Key, "ES": slotKey} {
			if !w.has(k) {
				t.Fatalf("the persist batch lacks the %s key", name)
			}
		}

		// No change: still one write, the journal record and EM only.
		must(t, s.Persist(1, nil, nil))
		if len(rb.writes) != 2 {
			t.Fatalf("%d writes after an empty persist, want 2", len(rb.writes))
		}
		w = rb.writes[1]
		if len(w.puts) != 2 || len(w.deletes) != 0 || !w.has(metaKey()) || !w.has(journalKey(1, 0)) {
			t.Fatalf("empty persist wrote %d puts, %d deletes; want EM and EU+1 only", len(w.puts), len(w.deletes))
		}

		if mb, ok := env.b.(*MemBackend); ok {
			requireSameDump(t, dumpBackend(t, env.b, allStorePrefixes...), mb.Dump(allStorePrefixes...), "MemBackend.Dump")
		}

		// A height not above E writes nothing.
		if err := s.Persist(1, nil, nil); err == nil {
			t.Fatal("persisting height E again was accepted")
		}
		if len(rb.writes) != 2 {
			t.Fatal("a refused persist wrote")
		}
	})
}

// TestJournalHoldsValuesOnly: the journal holds old values, old record
// fields and created code hashes - no tree node (O6).
func TestJournalHoldsValuesOnly(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		x, dep, c := tAddr(1), tAddr(2), tAddr(3)
		code := []byte{0x60, 0x80, 0x60, 0x40, 0x52}
		s := mustOpen(t, env.b)
		for i := 1; i <= 3; i++ {
			must(t, s.SetSlot(x, tKey(i), tVal(i)))
		}
		for i := 10; i < 40; i++ { // a deeper tree, so nodes change
			must(t, s.SetSlot(x, tKey(i), tVal(i)))
		}
		must(t, s.SetNonce(dep, 1))
		mustPersist(t, s, 0)
		r0 := mustRoot(t, s)

		must(t, s.SetSlot(x, tKey(1), tVal(100)))     // overwrite
		must(t, s.SetSlot(x, tKey(2), common.Hash{})) // delete
		must(t, s.SetSlot(x, tKey(4), tVal(4)))       // insert
		must(t, s.SetSlot(x, tKey(3), tVal(77)))      // changed and written back:
		must(t, s.SetSlot(x, tKey(3), tVal(3)))       // no entry
		must(t, s.SetNonce(dep, 2))
		must(t, s.SetNonce(c, 1))
		must(t, s.SetCode(c, code))
		mustPersist(t, s, 1)

		j, chunks, err := s.readJournal(1)
		must(t, err)
		if chunks != 1 || j.prevHeight != 0 || j.prevRoot != r0 {
			t.Fatalf("journal header: %d chunks, previous %d %x; want 1, 0 %x", chunks, j.prevHeight, j.prevRoot, r0)
		}
		olds := map[common.Hash]common.Hash{}
		for _, e := range j.slots {
			if e.addr != x {
				t.Fatalf("slot entry of %x", e.addr)
			}
			olds[e.key] = e.old
		}
		if len(j.slots) != 3 || olds[tKey(1)] != tVal(1) || olds[tKey(2)] != tVal(2) || olds[tKey(4)] != (common.Hash{}) {
			t.Fatalf("slot entries %v, want exactly k1=v1, k2=v2, k4=absent", olds)
		}
		recs := map[[common.AddressLength]byte]recFields{}
		for _, e := range j.records {
			recs[e.addr] = e.old
		}
		if len(j.records) != 2 || !recs[c].isZero() || recs[dep].nonce != 1 || recs[dep].codeHash != (common.Hash{}) || recs[dep].token != nil {
			t.Fatalf("record entries %+v, want c default and dep with nonce 1", j.records)
		}
		if len(j.created) != 1 || j.created[0] != codeHashOf(code) {
			t.Fatalf("created %x, want the new code hash", j.created)
		}
		size := 0
		for k, v := range dumpBackend(t, env.b, common.EVMUndoDBPrefix) {
			if bytes.HasPrefix([]byte(k), journalKey(1, 0)[:10]) {
				size += len(v)
			}
		}
		if size >= 200+90*3+5*(common.AddressLength-20) {
			t.Fatalf("journal of 3 slots and a contract is %d bytes: node bytes journalled?", size)
		}

		// A 3 MiB change set is split into chunks of at most 1 MiB.
		big := tAddr(9)
		const n = 40000
		for i := 0; i < n; i++ {
			var k common.Hash
			k[0], k[1], k[2] = byte(i>>16), byte(i>>8), byte(i)
			must(t, s.SetSlot(big, k, tVal(1+i%200)))
		}
		mustPersist(t, s, 2)
		jb, chunks, err := s.readJournal(2)
		must(t, err)
		if len(jb.slots) != n {
			t.Fatalf("big journal decodes to %d slots, want %d", len(jb.slots), n)
		}
		total := 0
		for i := 0; i < chunks; i++ {
			v, found, err := env.b.GetOptional(journalKey(2, uint32(i)))
			must(t, err)
			if !found || len(v) > journalChunkBytes {
				t.Fatalf("chunk %d: found %v, %d bytes", i, found, len(v))
			}
			total += len(v)
		}
		if chunks < 3 || total < 3<<20 {
			t.Fatalf("%d chunks, %d bytes; want a >3 MiB journal in >= 3 chunks", chunks, total)
		}
		if journalChunkBytes != 1<<20 {
			t.Fatalf("chunk size %d, want 1 MiB", journalChunkBytes)
		}
		// A chunk missing from the middle, or a stray key after the last
		// chunk, breaks the record.
		mid, _, err := env.b.GetOptional(journalKey(2, 1))
		must(t, err)
		tamper(t, env.b, nil, [][]byte{journalKey(2, 1)})
		if _, _, err := s.readJournal(2); err == nil {
			t.Fatal("a record without its middle chunk decoded")
		}
		tamper(t, env.b, []KV{{Key: journalKey(2, 1), Value: mid}, {Key: journalKey(2, uint32(chunks+1)), Value: []byte{}}}, nil)
		if _, _, err := s.readJournal(2); err == nil {
			t.Fatal("a record with a stray chunk key decoded")
		}
	})
}

// requireBroken: every state call of s is refused with ErrStoreBroken.
func requireBroken(t *testing.T, s *Store, ctx string) {
	t.Helper()
	a, k := tAddr(1), tKey(1)
	calls := map[string]error{}
	_, calls["Slot"] = s.Slot(a, k)
	calls["SetSlot"] = s.SetSlot(a, k, tVal(1))
	_, calls["RecordOf"] = s.RecordOf(a)
	calls["SetNonce"] = s.SetNonce(a, 1)
	calls["SetCode"] = s.SetCode(a, []byte{1})
	_, calls["Code"] = s.Code(a)
	calls["SetToken"] = s.SetToken(a, nil)
	_, calls["Tokens"] = s.Tokens()
	_, calls["HasState"] = s.HasState(a)
	_, calls["EVMRoot"] = s.EVMRoot()
	calls["Persist"] = s.Persist(s.Height()+1, nil, nil)
	calls["Discard"] = s.Discard()
	calls["DropCleanReads"] = s.DropCleanReads()
	_, _, calls["RootAt"] = s.RootAt(s.Height())
	calls["CanRewind"] = s.CanRewind(s.Height())
	_, _, _, calls["PrepareRewind"] = s.PrepareRewind(s.Height())
	calls["CommitRewind"] = s.CommitRewind(s.Height(), nil)
	for name, err := range calls {
		if !errors.Is(err, ErrStoreBroken) {
			t.Fatalf("%s: %s on a broken store returned %v, want ErrStoreBroken", ctx, name, err)
		}
	}
}

// TestPersistFaults (library half of T5): a failed persist write - before
// or after reaching the database - breaks the store for good; a store
// reopened from the backend finds the old point (before) or the new point
// (after), with its root.
func TestPersistFaults(t *testing.T) {
	forEachBackend(t, func(t *testing.T, outer *storeEnv) {
		setup := func() (*storeEnv, *Store, common.Hash, common.Hash) {
			env := freshEnv(t, outer)
			s := mustOpen(t, env.b)
			must(t, s.SetSlot(tAddr(1), tKey(1), tVal(1)))
			mustPersist(t, s, 0)
			r0 := mustRoot(t, s)
			must(t, s.SetSlot(tAddr(1), tKey(2), tVal(2)))
			must(t, s.SetNonce(tAddr(2), 5))
			must(t, s.SetCode(tAddr(2), []byte{0x60, 0x05}))
			return env, s, r0, mustRoot(t, s)
		}

		// Before the write.
		env, s, r0, _ := setup()
		before := dumpBackend(t, env.b, allStorePrefixes...)
		ran := env.failNext(t, database.BatchFaultBeforeWrite)
		err := s.Persist(1, []KV{{Key: []byte("SCx1"), Value: []byte{1}}}, nil)
		if !errors.Is(err, ErrStoreBroken) || !ran() {
			t.Fatalf("before-write fault: %v, injected %v", err, ran())
		}
		requireSameDump(t, before, dumpBackend(t, env.b, allStorePrefixes...), "before-write fault")
		if _, found, _ := env.b.GetOptional([]byte("SCx1")); found {
			t.Fatal("the extra key was written by a failed persist")
		}
		requireBroken(t, s, "after a before-write fault")
		requireSameDump(t, before, dumpBackend(t, env.b, allStorePrefixes...), "calls on the broken store")
		if re := mustOpen(t, env.b); re.Height() != 0 || mustRoot(t, re) != r0 {
			t.Fatalf("reopened after a before-write fault: E %d", re.Height())
		}

		// After the write.
		env, s, _, r1 := setup()
		ran = env.failNext(t, database.BatchFaultAfterWrite)
		err = s.Persist(1, []KV{{Key: []byte("SCx1"), Value: []byte{1}}}, nil)
		if !errors.Is(err, ErrStoreBroken) || !ran() {
			t.Fatalf("after-write fault: %v, injected %v", err, ran())
		}
		after := dumpBackend(t, env.b, allStorePrefixes...)
		requireBroken(t, s, "after an after-write fault")
		requireSameDump(t, after, dumpBackend(t, env.b, allStorePrefixes...), "calls on the broken store")
		re := mustOpen(t, env.b)
		if re.Height() != 1 || mustRoot(t, re) != r1 {
			t.Fatalf("reopened after an after-write fault: E %d, want 1 and the new root", re.Height())
		}
		if v, err := re.Slot(tAddr(1), tKey(2)); err != nil || v != tVal(2) {
			t.Fatal("the slot of the after-write persist is missing")
		}
		if _, found, _ := env.b.GetOptional([]byte("SCx1")); !found {
			t.Fatal("the extra key of the after-write persist is missing")
		}
	})
}

// TestAfterWriteFaultNoRetry (review guard): after an after-write fault the
// same store may not persist the point again - a retry rewrote its journal
// without the created code hashes, so a later rewind left an EC key behind
// forever. Through a reopened store the rewind is byte-exact.
func TestAfterWriteFaultNoRetry(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		s := mustOpen(t, env.b)
		mustPersist(t, s, 0)
		base := dumpBackend(t, env.b, allStorePrefixes...)
		must(t, s.SetCode(tAddr(1), []byte{9, 9}))
		must(t, s.SetNonce(tAddr(1), 1))
		ran := env.failNext(t, database.BatchFaultAfterWrite)
		if err := s.Persist(1, nil, nil); err == nil || !ran() {
			t.Fatal("the after-write fault did not fail the persist")
		}
		if err := s.Persist(1, nil, nil); !errors.Is(err, ErrStoreBroken) {
			t.Fatalf("a retry on the broken store: %v, want ErrStoreBroken", err)
		}
		re := mustOpen(t, env.b)
		j, _, err := re.readJournal(1)
		must(t, err)
		if len(j.created) != 1 {
			t.Fatalf("journal of 1 lists %d created codes, want 1", len(j.created))
		}
		rewindTo(t, re, 0)
		requireSameDump(t, base, dumpBackend(t, env.b, allStorePrefixes...), "rewind after an after-write fault")
	})
}

// TestAfterWriteFaultThenDiscard (review guard): Discard cannot bring a store
// whose database moved on back into use - it is refused, as is every read;
// a reopened store computes from the new point.
func TestAfterWriteFaultThenDiscard(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		s := mustOpen(t, env.b)
		must(t, s.SetSlot(tAddr(1), tKey(1), tVal(1)))
		mustPersist(t, s, 0)
		must(t, s.SetSlot(tAddr(1), tKey(1), tVal(2)))
		must(t, s.SetSlot(tAddr(1), tKey(2), tVal(3)))
		ran := env.failNext(t, database.BatchFaultAfterWrite)
		if err := s.Persist(1, nil, nil); err == nil || !ran() {
			t.Fatal("the after-write fault did not fail the persist")
		}
		if err := s.Discard(); !errors.Is(err, ErrStoreBroken) {
			t.Fatalf("Discard on a broken store: %v", err)
		}
		if _, err := s.Slot(tAddr(1), tKey(1)); !errors.Is(err, ErrStoreBroken) {
			t.Fatalf("Slot on a broken store: %v", err)
		}
		re := mustOpen(t, env.b)
		must(t, re.SetSlot(tAddr(1), tKey(3), tVal(4)))
		m := newRefModel()
		m.setSlot(tAddr(1), tKey(1), tVal(2))
		m.setSlot(tAddr(1), tKey(2), tVal(3))
		m.setSlot(tAddr(1), tKey(3), tVal(4))
		if mustRoot(t, re) != m.root() {
			t.Fatal("the reopened store does not compute from the new point")
		}
	})
}

// TestJournalCanonicalOnRead (review Minor 2): a record is read only in the
// form the store writes - every chunk but the last full, entries strictly
// ascending, no repeated created hash - and the ET value byte is the
// constant; anything else is an error naming the key.
func TestJournalCanonicalOnRead(t *testing.T) {
	forEachBackend(t, func(t *testing.T, outer *storeEnv) {
		build := func() (*storeEnv, *Store) {
			env := freshEnv(t, outer)
			s := mustOpen(t, env.b)
			mustPersist(t, s, 0)
			must(t, s.SetSlot(tAddr(1), tKey(1), tVal(1)))
			must(t, s.SetSlot(tAddr(2), tKey(1), tVal(1)))
			must(t, s.SetNonce(tAddr(1), 1))
			must(t, s.SetNonce(tAddr(2), 1))
			mustPersist(t, s, 1)
			return env, s
		}
		writeRecord := func(b Backend, chunks [][]byte) {
			var puts []KV
			for i, c := range chunks {
				puts = append(puts, KV{Key: journalKey(1, uint32(i)), Value: c})
			}
			tamper(t, b, puts, [][]byte{journalKey(1, 0)})
		}
		refuse := func(name string, env *storeEnv, s *Store) {
			t.Helper()
			_, _, err := s.readJournal(1)
			if !errors.Is(err, ErrRewindRefused) || !bytes.Contains([]byte(err.Error()), []byte(fmt.Sprintf("%x", journalKey(1, 0)[:10]))) {
				t.Fatalf("%s: readJournal %v, want a refusal naming the key", name, err)
			}
			if err := s.CanRewind(0); err == nil {
				t.Fatalf("%s: CanRewind accepted", name)
			}
		}

		env, s := build()
		v, _, err := env.b.GetOptional(journalKey(1, 0))
		must(t, err)
		writeRecord(env.b, [][]byte{v[:10], v[10:]}) // re-split
		tamper(t, env.b, []KV{{Key: journalKey(1, 0), Value: v[:10]}, {Key: journalKey(1, 1), Value: v[10:]}}, nil)
		refuse("re-split chunks", env, s)

		env, s = build()
		j, _, err := s.readJournal(1)
		must(t, err)
		bad := j
		bad.slots = []journalSlot{j.slots[1], j.slots[0]}
		writeRecord(env.b, splitJournal(encodeJournal(bad)))
		refuse("descending slot entries", env, s)
		bad.slots = []journalSlot{j.slots[0], j.slots[0]}
		writeRecord(env.b, splitJournal(encodeJournal(bad)))
		refuse("repeated slot entry", env, s)
		bad = j
		bad.records = []journalRec{j.records[1], j.records[0]}
		writeRecord(env.b, splitJournal(encodeJournal(bad)))
		refuse("descending record entries", env, s)
		bad = j
		bad.created = []common.Hash{{1}, {1}}
		writeRecord(env.b, splitJournal(encodeJournal(bad)))
		refuse("repeated created hash", env, s)
		writeRecord(env.b, splitJournal(encodeJournal(j)))
		if _, _, err := s.readJournal(1); err != nil {
			t.Fatalf("the canonical record re-written: %v", err)
		}

		// ET value byte.
		must(t, s.SetToken(tAddr(1), &TokenRecord{Name: []byte("n"), Symbol: []byte("s")}))
		mustPersist(t, s, 2)
		k1 := tAddr(1)
		tamper(t, env.b, []KV{{Key: append(append([]byte{}, common.EVMTokenIndexDBPrefix[:]...), k1[:]...), Value: []byte{2}}}, nil)
		if _, err := mustOpen(t, env.b).Tokens(); err == nil || !bytes.Contains([]byte(err.Error()), []byte(fmt.Sprintf("%x", tokenKey(k1)))) {
			t.Fatalf("an ET value of 2: %v, want an error naming the key", err)
		}
	})
}
