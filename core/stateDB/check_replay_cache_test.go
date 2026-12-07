package stateDB

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// Task 6 re-review minors, carried into Task 7 fix round 1 (item 9).

// replayHistory builds ONE history for the cached/uncached comparison: A
// holds 20 slots (over a small cap by itself), B and C 3 each (cached until
// the cap fills); B is touched, then others, then B again; C's slot 1 is
// deleted in one record and recreated in a later one; nonces change along.
func replayHistory(t *testing.T) *MemBackend {
	t.Helper()
	b := NewMemBackend()
	s := mustOpen(t, b)
	A, B, C := tAddr(10), tAddr(11), tAddr(12)
	for i := 1; i <= 20; i++ {
		must(t, s.SetSlot(A, tKey(i), tVal(i)))
	}
	for i := 1; i <= 3; i++ {
		must(t, s.SetSlot(B, tKey(i), tVal(100+i)))
		must(t, s.SetSlot(C, tKey(i), tVal(200+i)))
	}
	mustPersist(t, s, 0)
	steps := []func(){
		func() { must(t, s.SetSlot(B, tKey(1), tVal(301))) },                                           // 1: B
		func() { must(t, s.SetSlot(C, tKey(2), tVal(302))); must(t, s.SetNonce(C, 7)) },                // 2: C
		func() { must(t, s.SetSlot(A, tKey(5), tVal(303))); must(t, s.SetSlot(A, tKey(21), tVal(9))) }, // 3: A over the cap
		func() { must(t, s.SetSlot(B, tKey(2), tVal(304))) },                                           // 4: B again
		func() { must(t, s.SetSlot(C, tKey(1), common.Hash{})) },                                       // 5: C slot 1 deleted
		func() { must(t, s.SetSlot(A, tKey(6), tVal(305))); must(t, s.SetSlot(B, tKey(3), tVal(306))) },
		func() { must(t, s.SetSlot(C, tKey(1), tVal(307))) }, // 7: C slot 1 recreated
		func() { must(t, s.SetSlot(A, tKey(5), common.Hash{})); must(t, s.SetSlot(C, tKey(3), tVal(308))) },
	}
	for i, step := range steps {
		step()
		mustPersist(t, s, int64(i+1))
	}
	return b
}

// corruptJournalOld flips the last byte of the first slot's old value in
// the record of h, re-encoded canonically (a corruption only the replay
// sees).
func corruptJournalOld(t *testing.T, b Backend, h int64) {
	t.Helper()
	s := mustOpen(t, b)
	j, chunks, err := s.readJournal(h)
	must(t, err)
	if len(j.slots) == 0 {
		t.Fatalf("the record of %d changes no slot", h)
	}
	j.slots[0].old[31] ^= 0x01
	parts := splitJournal(encodeJournal(j))
	if len(parts) != chunks {
		t.Fatalf("re-encoding changed the chunk count %d -> %d", chunks, len(parts))
	}
	var puts []KV
	for i, p := range parts {
		puts = append(puts, KV{Key: journalKey(h, uint32(i)), Value: p})
	}
	tamper(t, b, puts, nil)
}

func checkWithCache(t *testing.T, b Backend, slots int) CheckResult {
	t.Helper()
	saved := replayCacheSlots
	replayCacheSlots = slots
	defer func() { replayCacheSlots = saved }()
	return CheckStoreWith(b, CheckOptions{})
}

func errStrings(errs []error) string {
	var out []string
	for _, e := range errs {
		out = append(out, e.Error())
	}
	return strings.Join(out, "\n")
}

// TestJournalReplayCachedEqualsUncached (item 9b): on one history the replay
// with every address cached, with a cap that leaves some uncached, and with
// nothing cached finds the same - nothing on the clean store, the same
// single finding on each corrupted one.
func TestJournalReplayCachedEqualsUncached(t *testing.T) {
	caps := []int{1 << 20, 8, 0}
	for _, corrupt := range []int64{0, 2, 4, 7} {
		t.Run(fmt.Sprintf("corrupt %d", corrupt), func(t *testing.T) {
			b := replayHistory(t)
			if corrupt > 0 {
				corruptJournalOld(t, b, corrupt)
			}
			var first string
			for i, c := range caps {
				r := checkWithCache(t, b, c)
				if len(r.ReadErrors) != 0 {
					t.Fatalf("cap %d: read errors %v", c, r.ReadErrors)
				}
				switch {
				case corrupt == 0 && len(r.Findings) != 0:
					t.Fatalf("cap %d: findings on a clean store: %v", c, r.Findings)
				case corrupt > 0 && len(r.Findings) != 1:
					t.Fatalf("cap %d: %d findings, want 1: %v", c, len(r.Findings), r.Findings)
				}
				got := errStrings(r.Findings)
				if i == 0 {
					first = got
				} else if got != first {
					t.Fatalf("cap %d finds\n%s\ncap %d finds\n%s", c, got, caps[0], first)
				}
			}
		})
	}
}

// vanishingChunk lists every key but answers "not found" for one: a chunk
// listed and then gone, as beside a running node.
type vanishingChunk struct {
	Backend
	key []byte
}

func (v vanishingChunk) GetOptional(key []byte) ([]byte, bool, error) {
	if bytes.Equal(key, v.key) {
		return nil, false, nil
	}
	return v.Backend.GetOptional(key)
}

// TestCheckJournalChunkVanishedIsARead (item 9a): a journal chunk listed and
// then not found is a read failure of the check (incomplete), not a
// finding; the node's own rewind still refuses it.
func TestCheckJournalChunkVanishedIsARead(t *testing.T) {
	mb := replayHistory(t)
	b := vanishingChunk{Backend: mb, key: journalKey(5, 0)}
	r := CheckStoreWith(b, CheckOptions{})
	if len(r.Findings) != 0 {
		t.Fatalf("a vanished chunk was reported as corruption: %v", r.Findings)
	}
	if len(r.ReadErrors) != 1 || !strings.Contains(r.ReadErrors[0].Error(), fmt.Sprintf("%x", journalKey(5, 0))) {
		t.Fatalf("read errors %v, want one naming the chunk", r.ReadErrors)
	}
	s := mustOpen(t, b)
	if err := s.CanRewind(3); err == nil || !strings.Contains(err.Error(), "rewind refused") {
		t.Fatalf("the node's rewind over a vanished chunk: %v, want a refusal", err)
	}
}

// TestCheckIncompleteReplayLine (item 9c): after a read failure the replay
// line says incomplete, never a mode the check did not finish.
func TestCheckIncompleteReplayLine(t *testing.T) {
	mb := replayHistory(t)
	r := CheckStoreWith(vanishingChunk{Backend: mb, key: journalKey(5, 0)}, CheckOptions{})
	if !strings.HasPrefix(r.JournalReplay, "incomplete") {
		t.Fatalf("journal replay %q after a read failure, want \"incomplete...\"", r.JournalReplay)
	}
	if r := CheckStoreWith(mb, CheckOptions{}); r.JournalReplay != "full" {
		t.Fatalf("journal replay %q on a sound read, want full", r.JournalReplay)
	}
}
