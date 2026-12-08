package stateDB

// Stage 2D, Task 7: journal retention (design sec. 5). Every persist point
// deletes, inside its own batch, the journal records at or below
// height - common.SnapshotRetentionBlocks, oldest first, at most
// JournalPrunePerPersist records a call, and moves the floor F in EM to the
// highest deleted height. Nodes may differ in F, never in roots.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

// withRetention sets common.SnapshotRetentionBlocks for the test.
func withRetention(t *testing.T, r int64) {
	t.Helper()
	saved := common.SnapshotRetentionBlocks
	common.SnapshotRetentionBlocks = r
	t.Cleanup(func() { common.SnapshotRetentionBlocks = saved })
}

// journalHeights lists the heights that have an EU key, ascending.
func journalHeights(t *testing.T, b Backend) []int64 {
	t.Helper()
	seen := map[int64]bool{}
	for k := range dumpBackend(t, b, common.EVMUndoDBPrefix) {
		if len(k) != 2+12 {
			t.Fatalf("malformed journal key %x", k)
		}
		seen[int64(binary.BigEndian.Uint64([]byte(k)[2:10]))] = true
	}
	out := make([]int64, 0, len(seen))
	for h := range seen {
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// retentionStep changes a slot and a nonce at h, so every record carries
// something to undo.
func retentionStep(t *testing.T, s *Store, h int64) {
	t.Helper()
	must(t, s.SetSlot(tAddr(1), tKey(int(h%5)), tVal(int(h)+1)))
	must(t, s.SetNonce(tAddr(2), uint64(h)+1))
	if h%7 == 3 {
		must(t, s.SetSlot(tAddr(3), tKey(int(h)), tVal(int(h))))
	}
}

// requireFloorConsistent: F is the height named by the lowest kept record,
// no record at or below F is stored, CanRewind(F) succeeds (when F >= 0),
// CanRewind(F-1) refuses, and the offline checker finds nothing.
func requireFloorConsistent(t *testing.T, s *Store, b Backend, ctx string) {
	t.Helper()
	f := s.JournalFloor()
	hs := journalHeights(t, b)
	if len(hs) > 0 && hs[0] <= f {
		t.Fatalf("%s: a record at %d is stored at or below the floor %d", ctx, hs[0], f)
	}
	if f >= 0 {
		if err := s.CanRewind(f); err != nil {
			t.Fatalf("%s: CanRewind(F=%d): %v", ctx, f, err)
		}
		if err := s.CanRewind(f - 1); !errors.Is(err, ErrRewindRefused) {
			t.Fatalf("%s: CanRewind(F-1=%d) = %v, want a refusal", ctx, f-1, err)
		}
		if len(hs) > 0 {
			j, _, err := s.readJournal(hs[0])
			must(t, err)
			if j.prevHeight != f {
				t.Fatalf("%s: the lowest kept record (%d) names %d, the floor is %d", ctx, hs[0], j.prevHeight, f)
			}
		}
	}
	if errs := CheckStore(b); len(errs) != 0 {
		t.Fatalf("%s: the checker finds %v", ctx, errs)
	}
}

// TestJournalRetention: with a window of 10, after the persists 0..100 the
// floor is 90 and exactly the records 91..100 are kept; no call removes more
// than JournalPrunePerPersist records; the record count never exceeds the
// window plus that cap (without pruning it would grow without bound); a
// rewind to F reproduces F's root.
func TestJournalRetention(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		const window = 10
		withRetention(t, window)
		s := mustOpen(t, env.b)
		roots := map[int64]common.Hash{}
		for h := int64(0); h <= 100; h++ {
			before := len(journalHeights(t, env.b))
			retentionStep(t, s, h)
			mustPersist(t, s, h)
			roots[h] = mustRoot(t, s)
			after := len(journalHeights(t, env.b))
			if removed := before + 1 - after; removed > JournalPrunePerPersist {
				t.Fatalf("persist %d removed %d records, the cap is %d", h, removed, JournalPrunePerPersist)
			}
			if after > window+JournalPrunePerPersist {
				t.Fatalf("after persist %d: %d journal records, more than the window %d + %d", h, after, window, JournalPrunePerPersist)
			}
			if want := max(h-window, -1); s.JournalFloor() != want {
				t.Fatalf("after persist %d: F = %d, want %d", h, s.JournalFloor(), want)
			}
		}
		if s.JournalFloor() != 90 {
			t.Fatalf("F = %d, want 90", s.JournalFloor())
		}
		hs := journalHeights(t, env.b)
		if len(hs) != 10 || hs[0] != 91 || hs[9] != 100 {
			t.Fatalf("kept records %v, want 91..100", hs)
		}
		if re := mustOpen(t, env.b); re.JournalFloor() != 90 || re.Height() != 100 {
			t.Fatalf("reopened: E %d F %d", re.Height(), re.JournalFloor())
		}
		requireFloorConsistent(t, s, env.b, "after 100 persists")

		root, _ := rewindTo(t, s, 90)
		if root != roots[90] || mustRoot(t, s) != roots[90] {
			t.Fatal("the rewind to F does not reproduce F's root")
		}
		if s.Height() != 90 || s.JournalFloor() != 90 {
			t.Fatalf("after the rewind to F: E %d F %d", s.Height(), s.JournalFloor())
		}
		requireFloorConsistent(t, s, env.b, "after the rewind to F")
		// The node goes on from F: the floor stays and the window refills.
		for h := int64(91); h <= 105; h++ {
			retentionStep(t, s, h)
			mustPersist(t, s, h)
		}
		if s.JournalFloor() != 95 {
			t.Fatalf("F = %d after going on from the floor, want 95", s.JournalFloor())
		}
		requireFloorConsistent(t, s, env.b, "after going on from the floor")
	})
}

// TestJournalRetentionBacklog: the first persist after a long gap (a sync
// batch, an idle node) finds more prunable records than the cap; each
// persist removes at most JournalPrunePerPersist, oldest first, and the
// backlog drains over the following persists. Heights with gaps: F is
// always a persist point.
func TestJournalRetentionBacklog(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		withRetention(t, 1_000_000)
		s := mustOpen(t, env.b)
		var heights []int64
		for h := int64(0); h < 400; h += 2 { // 200 records, every second height
			heights = append(heights, h)
		}
		for _, h := range heights {
			retentionStep(t, s, h)
			mustPersist(t, s, h)
		}
		if s.JournalFloor() != -1 {
			t.Fatalf("F = %d inside the window", s.JournalFloor())
		}
		common.SnapshotRetentionBlocks = 10
		next := int64(5000)
		wantFloors := []int64{heights[63], heights[127], heights[191], heights[199], heights[199]}
		for i, want := range wantFloors {
			before := len(journalHeights(t, env.b))
			retentionStep(t, s, next)
			mustPersist(t, s, next)
			if removed := before + 1 - len(journalHeights(t, env.b)); removed > JournalPrunePerPersist {
				t.Fatalf("persist %d removed %d records", next, removed)
			}
			if s.JournalFloor() != want {
				t.Fatalf("persist %d (#%d after the gap): F = %d, want %d", next, i, s.JournalFloor(), want)
			}
			requireFloorConsistent(t, s, env.b, fmt.Sprintf("persist %d", next))
			next++
		}
		// The first record above the gap leaves once it falls out of the window.
		for ; next <= 5010; next++ {
			retentionStep(t, s, next)
			mustPersist(t, s, next)
		}
		if s.JournalFloor() != 5000 {
			t.Fatalf("F = %d, want 5000", s.JournalFloor())
		}
		requireFloorConsistent(t, s, env.b, "after the backlog")
	})
}

// TestJournalRetentionCrashPoints: the prune is part of the persist batch -
// a write failing before it leaves the records and F as they were, one
// failing after it has removed them and moved F; either way the reopened
// store's F and EU keys agree.
func TestJournalRetentionCrashPoints(t *testing.T) {
	forEachBackend(t, func(t *testing.T, outer *storeEnv) {
		withRetention(t, 10)
		for _, f := range []database.BatchFault{database.BatchFaultBeforeWrite, database.BatchFaultAfterWrite} {
			env := freshEnv(t, outer)
			s := mustOpen(t, env.b)
			for h := int64(0); h <= 20; h++ {
				retentionStep(t, s, h)
				mustPersist(t, s, h)
			}
			if s.JournalFloor() != 10 {
				t.Fatalf("F = %d, want 10", s.JournalFloor())
			}
			before := journalHeights(t, env.b)
			retentionStep(t, s, 21)
			ran := env.failNext(t, f)
			if err := s.Persist(21, nil, nil); !errors.Is(err, ErrStoreBroken) || !ran() {
				t.Fatalf("fault %v: %v, injected %v", f, err, ran())
			}
			re := mustOpen(t, env.b)
			after := journalHeights(t, env.b)
			switch f {
			case database.BatchFaultBeforeWrite:
				if re.Height() != 20 || re.JournalFloor() != 10 || fmt.Sprint(after) != fmt.Sprint(before) {
					t.Fatalf("before the write: E %d F %d records %v, want 20, 10, %v", re.Height(), re.JournalFloor(), after, before)
				}
			default:
				if re.Height() != 21 || re.JournalFloor() != 11 || after[0] != 12 || after[len(after)-1] != 21 {
					t.Fatalf("after the write: E %d F %d records %v, want 21, 11, 12..21", re.Height(), re.JournalFloor(), after)
				}
			}
			requireFloorConsistent(t, re, env.b, fmt.Sprintf("reopened after fault %v", f))
		}
	})
}

// TestRewindAfterPruningDiffersOnlyInFloor: two stores with the same
// history, one pruning (window 10), one not; both rewound to a height above
// the pruning store's floor are byte-equal except for F in EM and the pruned
// EU records - the state, its roots and the kept records agree.
func TestRewindAfterPruningDiffersOnlyInFloor(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		a, b := freshEnv(t, env), freshEnv(t, env)
		sa, sb := mustOpen(t, a.b), mustOpen(t, b.b)
		withRetention(t, 10)
		for h := int64(0); h <= 60; h++ {
			common.SnapshotRetentionBlocks = 10
			retentionStep(t, sa, h)
			mustPersist(t, sa, h)
			common.SnapshotRetentionBlocks = 1_000_000
			retentionStep(t, sb, h)
			mustPersist(t, sb, h)
		}
		if sa.JournalFloor() != 50 || sb.JournalFloor() != -1 {
			t.Fatalf("floors %d and %d, want 50 and -1", sa.JournalFloor(), sb.JournalFloor())
		}
		ra, _ := rewindTo(t, sa, 55)
		rb, _ := rewindTo(t, sb, 55)
		if ra != rb {
			t.Fatal("the rewound roots differ")
		}
		da, db := dumpBackend(t, a.b, allStorePrefixes...), dumpBackend(t, b.b, allStorePrefixes...)
		requireSameDump(t, dumpBackend(t, b.b, statePrefixes...), dumpBackend(t, a.b, statePrefixes...), "the current state")
		for k, v := range db {
			if k[:2] == string(common.EVMUndoDBPrefix[:]) {
				h := int64(binary.BigEndian.Uint64([]byte(k)[2:10]))
				if _, kept := da[k]; !kept {
					if h > 50 {
						t.Fatalf("record %d is missing from the pruning store", h)
					}
					continue
				}
				if string(da[k]) != string(v) {
					t.Fatalf("kept record %d differs", h)
				}
			}
		}
		for k := range da {
			if _, ok := db[k]; !ok {
				t.Fatalf("key %x only in the pruning store", k)
			}
		}
		ma, err := decodeMeta(da[string(metaKey())])
		must(t, err)
		mb, err := decodeMeta(db[string(metaKey())])
		must(t, err)
		if ma.floor != 50 || mb.floor != -1 {
			t.Fatalf("EM floors %d and %d", ma.floor, mb.floor)
		}
		ma.floor = mb.floor
		if string(encodeMeta(ma)) != string(encodeMeta(mb)) {
			t.Fatal("EM differs in more than the floor")
		}
	})
}

// TestRetentionCoversForkRewinds: the shipped window covers every rewind
// the node promises (the init check would stop the binary otherwise), and
// a window below the fork depth is reported.
func TestRetentionCoversForkRewinds(t *testing.T) {
	if err := common.CheckRetentionCoversRewinds(); err != nil {
		t.Fatal(err)
	}
	if common.SnapshotRetentionBlocks < common.MaxForkRewindDepth {
		t.Fatal("the retention window is shorter than the fork rewind depth")
	}
	withRetention(t, common.MaxForkRewindDepth-1)
	if common.CheckRetentionCoversRewinds() == nil {
		t.Fatal("a window below the fork depth was accepted")
	}
}

// putRaw writes key=value straight into the backend (a stray or malformed
// journal key the store never wrote).
func putRaw(t *testing.T, b Backend, key, value []byte) {
	t.Helper()
	must(t, b.Write("test-raw", []KV{{Key: key, Value: value}}, nil))
}

// captureJournalWarnings replaces journalWarning by a recorder.
func captureJournalWarnings(t *testing.T) *[]string {
	t.Helper()
	got := &[]string{}
	saved := journalWarning
	journalWarning = func(m string) { *got = append(*got, m) }
	t.Cleanup(func() { journalWarning = saved })
	return got
}

// TestPruningNeverLowersTheFloor (fix round 1, item 2): stray EU keys at or
// below F - JournalPrunePerPersist of them, enough to fill a pruning call -
// are skipped: F only moves up, the strays are left for the offline checker.
func TestPruningNeverLowersTheFloor(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		withRetention(t, 10)
		s := mustOpen(t, env.b)
		for h := int64(0); h <= 110; h++ {
			retentionStep(t, s, h)
			mustPersist(t, s, h)
		}
		if s.JournalFloor() != 100 {
			t.Fatalf("F = %d, want 100", s.JournalFloor())
		}
		for h := int64(0); h < JournalPrunePerPersist; h++ {
			putRaw(t, env.b, journalKey(h, 0), []byte{0xBA, 0xD0})
		}
		retentionStep(t, s, 111)
		mustPersist(t, s, 111)
		if s.JournalFloor() != 101 {
			t.Fatalf("after stray keys below F: F = %d, want 101", s.JournalFloor())
		}
		re := mustOpen(t, env.b)
		if re.JournalFloor() != 101 {
			t.Fatalf("stored F = %d, want 101", re.JournalFloor())
		}
		for h := int64(0); h < JournalPrunePerPersist; h++ {
			if _, found, err := env.b.GetOptional(journalKey(h, 0)); err != nil || !found {
				t.Fatalf("the stray key of %d was deleted (found %v, %v)", h, found, err)
			}
		}
	})
}

// TestPruningSkipsAMalformedJournalKey (fix round 1, item 3): a key under
// EU that is not height+chunk does not stop retention for good - it is not
// a journal record, so skipping it keeps the chain whole; one WARNING names
// it and sends the operator to checkEVMState; F passes it.
func TestPruningSkipsAMalformedJournalKey(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		withRetention(t, 10)
		warnings := captureJournalWarnings(t)
		s := mustOpen(t, env.b)
		for h := int64(0); h <= 20; h++ {
			retentionStep(t, s, h)
			mustPersist(t, s, h)
		}
		bad := append(journalKey(12, 0), 0x00)
		putRaw(t, env.b, bad, []byte{1})
		for h := int64(21); h <= 40; h++ {
			retentionStep(t, s, h)
			mustPersist(t, s, h)
		}
		if s.JournalFloor() != 30 {
			t.Fatalf("F = %d, want 30: a malformed key stopped retention", s.JournalFloor())
		}
		if len(*warnings) != 1 {
			t.Fatalf("warnings %q, want exactly one", *warnings)
		}
		w := (*warnings)[0]
		for _, want := range []string{"WARNING:", fmt.Sprintf("%x", bad), "checkEVMState"} {
			if !strings.Contains(w, want) {
				t.Fatalf("the warning %q does not name %q", w, want)
			}
		}
		if _, found, _ := env.b.GetOptional(bad); !found {
			t.Fatal("the malformed key was deleted; it is left for the checker")
		}
	})
}
