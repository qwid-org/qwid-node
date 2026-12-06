package stateDB

import (
	"bytes"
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
		must(t, s.Persist(0, extra))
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
		must(t, s.Persist(1, nil))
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
		if err := s.Persist(1, nil); err == nil {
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
		recs := map[[20]byte]recFields{}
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
		if size >= 200+90*3 {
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

// TestPersistFaults (library half of T5): a persist failing before its
// write leaves the database byte-identical and the store usable; one
// failing after it leaves the database fully at the new point.
func TestPersistFaults(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		s := mustOpen(t, env.b)
		must(t, s.SetSlot(tAddr(1), tKey(1), tVal(1)))
		mustPersist(t, s, 0)
		r0 := mustRoot(t, s)

		// Before the write, then a retry.
		must(t, s.SetSlot(tAddr(1), tKey(2), tVal(2)))
		must(t, s.SetNonce(tAddr(2), 5))
		r1 := mustRoot(t, s)
		before := dumpBackend(t, env.b, allStorePrefixes...)
		ran := env.failNext(t, database.BatchFaultBeforeWrite)
		if err := s.Persist(1, []KV{{Key: []byte("SCx1"), Value: []byte{1}}}); err == nil {
			t.Fatal("a failed write reported success")
		}
		if !ran() {
			t.Fatal("the fault was not injected")
		}
		requireSameDump(t, before, dumpBackend(t, env.b, allStorePrefixes...), "before-write fault")
		if _, found, _ := env.b.GetOptional([]byte("SCx1")); found {
			t.Fatal("the extra key was written by a failed persist")
		}
		re := mustOpen(t, env.b)
		if re.Height() != 0 || mustRoot(t, re) != r0 {
			t.Fatalf("reopened after a before-write fault: E %d", re.Height())
		}
		if mustRoot(t, s) != r1 || s.Height() != 0 {
			t.Fatal("the overlay was not kept after a before-write fault")
		}
		mustPersist(t, s, 1) // retry
		if re := mustOpen(t, env.b); re.Height() != 1 || mustRoot(t, re) != r1 {
			t.Fatal("the retried persist did not land")
		}

		// Before the write, then a discard.
		must(t, s.SetSlot(tAddr(1), tKey(1), tVal(50)))
		ran = env.failNext(t, database.BatchFaultBeforeWrite)
		if err := s.Persist(2, nil); err == nil || !ran() {
			t.Fatal("the second injected fault did not fail the persist")
		}
		s.Discard()
		if v, err := s.Slot(tAddr(1), tKey(1)); err != nil || v != tVal(1) || mustRoot(t, s) != r1 {
			t.Fatal("Discard after a failed persist did not return to E's state")
		}
		mustPersist(t, s, 2)

		// After the write: the database is at the new point.
		must(t, s.SetSlot(tAddr(3), tKey(3), tVal(3)))
		r3 := mustRoot(t, s)
		ran = env.failNext(t, database.BatchFaultAfterWrite)
		if err := s.Persist(3, []KV{{Key: []byte("SCx3"), Value: []byte{3}}}); err == nil || !ran() {
			t.Fatal("the after-write fault did not fail the persist")
		}
		re = mustOpen(t, env.b)
		if re.Height() != 3 || mustRoot(t, re) != r3 {
			t.Fatalf("reopened after an after-write fault: E %d, want 3 and the new root", re.Height())
		}
		if v, err := re.Slot(tAddr(3), tKey(3)); err != nil || v != tVal(3) {
			t.Fatal("the slot of the after-write persist is missing")
		}
		if _, found, _ := env.b.GetOptional([]byte("SCx3")); !found {
			t.Fatal("the extra key of the after-write persist is missing")
		}
	})
}
