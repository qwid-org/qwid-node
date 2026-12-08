package stateDB

import (
	"errors"
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

// applyBase writes the state below the rewind target: block h of the
// common prefix of both histories.
func applyBase(t *testing.T, s *Store, h int64) {
	t.Helper()
	if h == 0 {
		for i := 0; i < 4; i++ {
			must(t, s.SetSlot(tAddr(1), tKey(i), tVal(i+1)))
		}
		must(t, s.SetSlot(tAddr(2), tKey(0), tVal(20)))
		must(t, s.SetSlot(tAddr(2), tKey(1), tVal(21)))
		must(t, s.SetNonce(tAddr(7), 1))
		must(t, s.SetCode(tAddr(7), []byte{0x60, 0x07}))
	}
	must(t, s.SetSlot(tAddr(5), tKey(int(h%8)), tVal(int(100+h))))
	must(t, s.SetNonce(tAddr(6), uint64(h+1)))
}

// applyAbove writes block i (1..m) above the target: the first one
// registers a token, creates a contract, zeroes a slot and empties a
// storage tree (its address returns to default); a slot changes in the
// first and in the last block.
func applyAbove(t *testing.T, s *Store, p int64, i, m int) {
	t.Helper()
	if i == 1 {
		must(t, s.SetNonce(tAddr(4), 1))
		must(t, s.SetCode(tAddr(4), []byte{0x60, 0x04, 0x60}))
		must(t, s.SetToken(tAddr(4), &TokenRecord{RegHeight: p + 1, Decimals: 8, Name: []byte("Tok\xff"), Symbol: []byte("TK")}))
		must(t, s.SetNonce(tAddr(3), 1))
		must(t, s.SetCode(tAddr(3), []byte{0x60, 0x03}))
		must(t, s.SetSlot(tAddr(3), tKey(0), tVal(30)))
		must(t, s.SetSlot(tAddr(1), tKey(0), common.Hash{}))
		must(t, s.SetSlot(tAddr(2), tKey(0), common.Hash{}))
		must(t, s.SetSlot(tAddr(2), tKey(1), common.Hash{}))
		must(t, s.SetSlot(tAddr(1), tKey(1), tVal(200)))
	}
	if i == m {
		must(t, s.SetSlot(tAddr(1), tKey(1), tVal(201)))
	}
	must(t, s.SetSlot(tAddr(5), tKey(i%8), tVal(300+i)))
	must(t, s.SetNonce(tAddr(6), uint64(1000+i)))
	if i%3 == 2 { // a second contract with the code of tAddr(3): no new EC key
		must(t, s.SetNonce(tAddr(8), 1))
		must(t, s.SetCode(tAddr(8), []byte{0x60, 0x03}))
	}
}

func rewindTo(t *testing.T, s *Store, target int64) (common.Hash, []int64) {
	t.Helper()
	if err := s.CanRewind(target); err != nil {
		t.Fatalf("CanRewind(%d): %v", target, err)
	}
	root, _, undone, err := s.PrepareRewind(target)
	if err != nil {
		t.Fatalf("PrepareRewind(%d): %v", target, err)
	}
	if err := s.CommitRewind(target, nil); err != nil {
		t.Fatalf("CommitRewind(%d): %v", target, err)
	}
	return root, undone
}

// TestRewindEqualsNeverApplied (T4): a rewind to P leaves every key of every
// store prefix byte-equal to a database that never went past P, and
// re-applying the same blocks returns to the original tip.
func TestRewindEqualsNeverApplied(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		const p = 6
		for _, m := range []int{1, 5, 21} {
			a, b := freshEnv(t, env), freshEnv(t, env)
			sa, sb := mustOpen(t, a.b), mustOpen(t, b.b)
			for h := int64(0); h <= p; h++ {
				applyBase(t, sa, h)
				mustPersist(t, sa, h)
				applyBase(t, sb, h)
				mustPersist(t, sb, h)
			}
			rootP := mustRoot(t, sa)
			for i := 1; i <= m; i++ {
				applyAbove(t, sb, p, i, m)
				mustPersist(t, sb, p+int64(i))
			}
			tipRoot := mustRoot(t, sb)
			tipDump := dumpBackend(t, b.b, allStorePrefixes...)

			root, undone := rewindTo(t, sb, p)
			if root != rootP {
				t.Fatalf("m=%d: rewound root %x, want %x", m, root, rootP)
			}
			var want []int64
			for h := int64(p + m); h > p; h-- {
				want = append(want, h)
			}
			if !reflect.DeepEqual(undone, want) {
				t.Fatalf("m=%d: undone %v, want %v", m, undone, want)
			}
			requireSameDump(t, dumpBackend(t, a.b, allStorePrefixes...), dumpBackend(t, b.b, allStorePrefixes...), fmt.Sprintf("m=%d rewound against never applied", m))
			if sb.Height() != p || mustRoot(t, sb) != rootP {
				t.Fatalf("m=%d: store after the rewind: E %d", m, sb.Height())
			}
			if re := mustOpen(t, b.b); re.Height() != p || mustRoot(t, re) != rootP {
				t.Fatalf("m=%d: reopened after the rewind: E %d", m, re.Height())
			}

			for i := 1; i <= m; i++ {
				applyAbove(t, sb, p, i, m)
				mustPersist(t, sb, p+int64(i))
			}
			if mustRoot(t, sb) != tipRoot {
				t.Fatalf("m=%d: re-applied tip root differs", m)
			}
			requireSameDump(t, tipDump, dumpBackend(t, b.b, allStorePrefixes...), fmt.Sprintf("m=%d re-applied", m))
		}
	})
}

// TestRewindEqualsNeverAppliedRandom: T4 over random histories (contract
// creation, return to default, discards, reverts, height gaps).
func TestRewindEqualsNeverAppliedRandom(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		for _, seed := range []int64{7, 11, 99, 2026} {
			r := rand.New(rand.NewSource(seed))
			ops := make([][4]int, 600)
			for i := range ops {
				ops[i] = [4]int{r.Intn(10), r.Intn(1000), r.Intn(1000), r.Intn(1000)}
			}
			ctx := fmt.Sprintf("seed %d (%s)", seed, env.name)
			// B runs everything and records where each persist point ended.
			b := freshEnv(t, env)
			db := newOpDriver(t, b.b, ctx+" B")
			var points []int64
			var opsAt []int
			for i, op := range ops {
				before := db.height
				db.step(op[0], op[1], op[2], op[3])
				if db.height != before {
					points = append(points, db.height)
					opsAt = append(opsAt, i+1)
				}
			}
			if len(points) < 6 {
				t.Fatalf("%s: only %d persist points", ctx, len(points))
			}
			tipRoot := mustRoot(t, db.s)
			tipDump := dumpBackend(t, b.b, allStorePrefixes...)
			back := 1 + r.Intn(len(points)-2)
			if back > 25 {
				back = 25
			}
			idx := len(points) - 1 - back
			target := points[idx]

			// A stops at the target.
			a := freshEnv(t, env)
			da := newOpDriver(t, a.b, ctx+" A")
			for _, op := range ops[:opsAt[idx]] {
				da.step(op[0], op[1], op[2], op[3])
			}
			if da.height != target {
				t.Fatalf("%s: A stopped at %d, want %d", ctx, da.height, target)
			}

			root, _ := rewindTo(t, db.s, target)
			if root != mustRoot(t, da.s) {
				t.Fatalf("%s: rewound root differs from A's", ctx)
			}
			requireSameDump(t, dumpBackend(t, a.b, allStorePrefixes...), dumpBackend(t, b.b, allStorePrefixes...), ctx+fmt.Sprintf(": rewind %d -> %d", points[len(points)-1], target))

			// Re-apply on B's store from A's driver state.
			da.s = db.s
			for _, op := range ops[opsAt[idx]:] {
				da.step(op[0], op[1], op[2], op[3])
			}
			if mustRoot(t, db.s) != tipRoot {
				t.Fatalf("%s: re-applied tip root differs", ctx)
			}
			requireSameDump(t, tipDump, dumpBackend(t, b.b, allStorePrefixes...), ctx+": re-applied")
		}
	})
}

// TestRewindOldestValueWins: with a key changed in several undone records,
// the value of the oldest record is restored.
func TestRewindOldestValueWins(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		s := mustOpen(t, env.b)
		a := tAddr(1)
		must(t, s.SetSlot(a, tKey(1), tVal(1)))
		must(t, s.SetNonce(a, 1))
		mustPersist(t, s, 0)
		must(t, s.SetSlot(a, tKey(1), tVal(2)))
		must(t, s.SetNonce(a, 2))
		mustPersist(t, s, 1)
		must(t, s.SetSlot(a, tKey(1), tVal(3)))
		must(t, s.SetNonce(a, 3))
		mustPersist(t, s, 2)
		rewindTo(t, s, 0)
		v, err := s.Slot(a, tKey(1))
		must(t, err)
		r, err := s.RecordOf(a)
		must(t, err)
		if v != tVal(1) || r.Nonce != 1 {
			t.Fatalf("after the rewind: slot %x nonce %d, want the values of height 0", v, r.Nonce)
		}
	})
}

// buildChain persists the given heights, each with a change, and returns
// the root at each.
func buildChain(t *testing.T, s *Store, heights []int64) map[int64]common.Hash {
	t.Helper()
	roots := map[int64]common.Hash{}
	for _, h := range heights {
		must(t, s.SetSlot(tAddr(1), tKey(int(h)), tVal(int(h)+1)))
		must(t, s.SetNonce(tAddr(2), uint64(h)+1))
		mustPersist(t, s, h)
		roots[h] = mustRoot(t, s)
	}
	return roots
}

func tamper(t *testing.T, b Backend, puts []KV, deletes [][]byte) {
	t.Helper()
	if err := b.Write("test-tamper", puts, deletes); err != nil {
		t.Fatal(err)
	}
}

// TestCanRewindRefusals (T6): each refusal touches nothing - not the
// database, not the overlay.
func TestCanRewindRefusals(t *testing.T) {
	forEachBackend(t, func(t *testing.T, outer *storeEnv) {
		cases := []struct {
			name    string
			heights []int64
			target  int64
			setup   func(t *testing.T, s *Store, b Backend)
		}{
			{"above E", []int64{0, 1, 2}, 3, nil},
			{"below zero", []int64{0, 1, 2}, -1, nil},
			{"not a persist point", []int64{0, 2, 4, 6}, 3, nil},
			{"below F", []int64{0, 1, 2, 3, 4, 5}, 2, func(t *testing.T, s *Store, b Backend) {
				m := s.meta
				m.floor = 3
				tamper(t, b, []KV{{Key: metaKey(), Value: encodeMeta(m)}}, nil)
			}},
			{"record missing in the middle", []int64{0, 1, 2, 3, 4, 5}, 2, func(t *testing.T, s *Store, b Backend) {
				tamper(t, b, nil, [][]byte{journalKey(4, 0)})
			}},
			{"record truncated", []int64{0, 1, 2, 3, 4, 5}, 2, func(t *testing.T, s *Store, b Backend) {
				v, _, err := b.GetOptional(journalKey(4, 0))
				must(t, err)
				tamper(t, b, []KV{{Key: journalKey(4, 0), Value: v[:len(v)-3]}}, nil)
			}},
			{"record without its header", []int64{0, 1, 2, 3, 4, 5}, 2, func(t *testing.T, s *Store, b Backend) {
				tamper(t, b, []KV{{Key: journalKey(3, 0), Value: []byte{1, 2}}}, nil)
			}},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				env := freshEnv(t, outer)
				s := mustOpen(t, env.b)
				buildChain(t, s, c.heights)
				if c.setup != nil {
					c.setup(t, s, env.b)
					s = mustOpen(t, env.b)
				}
				must(t, s.SetSlot(tAddr(9), tKey(9), tVal(9)))
				before := dumpBackend(t, env.b, allStorePrefixes...)
				if err := s.CanRewind(c.target); err == nil {
					t.Fatal("CanRewind accepted")
				} else if !errors.Is(err, ErrRewindRefused) {
					t.Fatalf("refusal %v does not wrap ErrRewindRefused", err)
				}
				if v, err := s.Slot(tAddr(9), tKey(9)); err != nil || v != tVal(9) {
					t.Fatal("CanRewind touched the overlay")
				}
				requireSameDump(t, before, dumpBackend(t, env.b, allStorePrefixes...), "CanRewind")
				if _, _, _, err := s.PrepareRewind(c.target); err == nil {
					t.Fatal("PrepareRewind accepted")
				}
				requireSameDump(t, before, dumpBackend(t, env.b, allStorePrefixes...), "PrepareRewind")
				if err := s.CommitRewind(c.target, nil); err == nil {
					t.Fatal("CommitRewind without a prepared rewind accepted")
				}
				requireSameDump(t, before, dumpBackend(t, env.b, allStorePrefixes...), "CommitRewind")
			})
		}
	})
}

// TestRewindRootMismatch (T6): a tampered old value makes the recomputed
// root differ; PrepareRewind reports target, E and both roots and the
// database stays at E.
func TestRewindRootMismatch(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		s := mustOpen(t, env.b)
		roots := buildChain(t, s, []int64{0, 1, 2, 3})
		j, _, err := s.readJournal(2)
		must(t, err)
		j.slots[0].old[31] ^= 0x01
		var puts []KV
		for i, c := range splitJournal(encodeJournal(j)) {
			puts = append(puts, KV{Key: journalKey(2, uint32(i)), Value: c})
		}
		tamper(t, env.b, puts, nil)
		before := dumpBackend(t, env.b, allStorePrefixes...)
		if err := s.CanRewind(1); err != nil {
			t.Fatalf("a decodable chain was refused: %v", err)
		}
		_, _, _, err = s.PrepareRewind(1)
		var mm *RewindRootMismatchError
		if !errors.As(err, &mm) {
			t.Fatalf("PrepareRewind: %v, want a RewindRootMismatchError", err)
		}
		if mm.Target != 1 || mm.Height != 3 || mm.Want != roots[1] || mm.Got == roots[1] {
			t.Fatalf("mismatch %+v", mm)
		}
		for _, part := range []string{"1", "3", fmt.Sprintf("%x", mm.Want[:]), fmt.Sprintf("%x", mm.Got[:])} {
			if !strings.Contains(err.Error(), part) {
				t.Fatalf("error %q does not name %s", err, part)
			}
		}
		requireSameDump(t, before, dumpBackend(t, env.b, allStorePrefixes...), "root mismatch")
		if err := s.CommitRewind(1, nil); err == nil {
			t.Fatal("CommitRewind after a mismatch accepted")
		}
		if s.Height() != 3 || mustRoot(t, s) != roots[3] {
			t.Fatal("the store is not back at E after a mismatch")
		}
	})
}

// TestRewindFaults (library half of T5 for the rewind batch): a failed
// rewind write breaks the store; a reopened store is at the old tip
// (before) or at the target (after).
func TestRewindFaults(t *testing.T) {
	forEachBackend(t, func(t *testing.T, outer *storeEnv) {
		for _, f := range []database.BatchFault{database.BatchFaultBeforeWrite, database.BatchFaultAfterWrite} {
			env := freshEnv(t, outer)
			s := mustOpen(t, env.b)
			roots := buildChain(t, s, []int64{0, 1, 2, 3})
			before := dumpBackend(t, env.b, allStorePrefixes...)
			_, _, _, err := s.PrepareRewind(1)
			must(t, err)
			ran := env.failNext(t, f)
			if err := s.CommitRewind(1, nil); !errors.Is(err, ErrStoreBroken) || !ran() {
				t.Fatalf("fault %d: %v, injected %v", f, err, ran())
			}
			requireBroken(t, s, fmt.Sprintf("after rewind fault %d", f))
			re := mustOpen(t, env.b)
			if f == database.BatchFaultBeforeWrite {
				requireSameDump(t, before, dumpBackend(t, env.b, allStorePrefixes...), "rewind before-write fault")
				if re.Height() != 3 || mustRoot(t, re) != roots[3] {
					t.Fatal("reopened after a failed rewind: not at the old tip")
				}
			} else if re.Height() != 1 || mustRoot(t, re) != roots[1] {
				t.Fatal("reopened after an after-write rewind fault: not at the target")
			}
		}
	})
}

// TestRootAt: every persist point's root; heights that are not persist
// points, or lie outside [F, E], are errors.
func TestRootAt(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		s := mustOpen(t, env.b)
		heights := []int64{0, 2, 4, 6, 8}
		roots := buildChain(t, s, heights)
		for _, h := range heights {
			got, _, err := s.RootAt(h)
			if err != nil || got != roots[h] {
				t.Fatalf("RootAt(%d) = %x, %v; want %x", h, got, err, roots[h])
			}
		}
		for _, h := range []int64{-1, 1, 3, 5, 7, 9} {
			if _, _, err := s.RootAt(h); err == nil {
				t.Fatalf("RootAt(%d) accepted", h)
			}
		}
		m := s.meta
		m.floor = 4
		tamper(t, env.b, []KV{{Key: metaKey(), Value: encodeMeta(m)}}, nil)
		s = mustOpen(t, env.b)
		if s.JournalFloor() != 4 {
			t.Fatalf("JournalFloor %d, want 4", s.JournalFloor())
		}
		if _, _, err := s.RootAt(2); err == nil {
			t.Fatal("RootAt below F accepted")
		}
		if got, _, err := s.RootAt(4); err != nil || got != roots[4] {
			t.Fatal("RootAt(F) refused")
		}
	})
}

// TestOpenEmptyStore: no EM key is the empty state before genesis.
func TestOpenEmptyStore(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		s := mustOpen(t, env.b)
		if s.Height() != -1 || s.JournalFloor() != -1 || mustRoot(t, s) != EmptyRoot {
			t.Fatalf("empty store: E %d F %d", s.Height(), s.JournalFloor())
		}
		mustPersist(t, s, 0)
		j, _, err := s.readJournal(0)
		must(t, err)
		if j.prevHeight != -1 || j.prevRoot != EmptyRoot {
			t.Fatalf("genesis record names %d %x, want -1 and EMPTY", j.prevHeight, j.prevRoot)
		}
		tamper(t, env.b, []KV{{Key: metaKey(), Value: []byte{1, 2, 3}}}, nil)
		if _, err := OpenStore(env.b); err == nil {
			t.Fatal("an undecodable EM was accepted")
		}
	})
}
