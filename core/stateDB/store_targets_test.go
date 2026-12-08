package stateDB

// Stage 2D, Task 7 (carried M4): the rewind-target search and the start-up
// walk decide many candidate heights with ONE walk of the journal chain.
// RewindTargets answers exactly what CanRewind and RootAt answer, reading
// each record once.

import (
	"bytes"
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// journalReadCounter counts the reads of EU keys.
type journalReadCounter struct {
	Backend
	reads int
}

func (c *journalReadCounter) GetOptional(key []byte) ([]byte, bool, error) {
	if bytes.HasPrefix(key, common.EVMUndoDBPrefix[:]) {
		c.reads++
	}
	return c.Backend.GetOptional(key)
}

// TestRewindTargetsAgreeWithCanRewind: for every height of chains with
// gaps, a floor and each kind of damage, RewindTargets.Check refuses
// exactly what CanRewind refuses and gives RootAt's root.
func TestRewindTargetsAgreeWithCanRewind(t *testing.T) {
	forEachBackend(t, func(t *testing.T, outer *storeEnv) {
		heights := []int64{0, 1, 2, 4, 5, 8, 9, 10, 13}
		for _, c := range []struct {
			name  string
			setup func(t *testing.T, s *Store, b Backend)
		}{
			{"whole", nil},
			{"floor", func(t *testing.T, s *Store, b Backend) {
				tamper(t, b, nil, [][]byte{journalKey(0, 0), journalKey(1, 0), journalKey(2, 0)})
				m := s.meta
				m.floor = 2
				tamper(t, b, []KV{{Key: metaKey(), Value: encodeMeta(m)}}, nil)
			}},
			{"record missing", func(t *testing.T, s *Store, b Backend) {
				tamper(t, b, nil, [][]byte{journalKey(8, 0)})
			}},
			{"record truncated", func(t *testing.T, s *Store, b Backend) {
				v, _, err := b.GetOptional(journalKey(5, 0))
				must(t, err)
				tamper(t, b, []KV{{Key: journalKey(5, 0), Value: v[:len(v)-1]}}, nil)
			}},
			{"record names a later height", func(t *testing.T, s *Store, b Backend) {
				v, _, err := b.GetOptional(journalKey(9, 0))
				must(t, err)
				v = append([]byte{}, v...)
				copy(v[8:16], common.GetByteInt64(11)) // u64 little-endian
				tamper(t, b, []KV{{Key: journalKey(9, 0), Value: v}}, nil)
			}},
		} {
			t.Run(c.name, func(t *testing.T) {
				env := freshEnv(t, outer)
				s := mustOpen(t, env.b)
				buildChain(t, s, heights)
				if c.setup != nil {
					c.setup(t, s, env.b)
					s = mustOpen(t, env.b)
				}
				w, err := s.RewindTargets()
				must(t, err)
				// Out of order on purpose: the walk is extended on demand.
				for _, h := range []int64{13, 5, 10, 14, 0, -1, 2, 9, 1, 4, 3, 8, 12, 6, 7, 11} {
					root, _, got := w.Check(h)
					want := s.CanRewind(h)
					if (got == nil) != (want == nil) {
						t.Fatalf("height %d: Check %v, CanRewind %v", h, got, want)
					}
					if want == nil {
						r, _, err := s.RootAt(h)
						if err != nil || r != root {
							t.Fatalf("height %d: Check root %x, RootAt %x (%v)", h, root, r, err)
						}
					}
				}
			})
		}
	})
}

// TestRewindTargetsReadEachRecordOnce: deciding 129 candidates (a 128-point
// rewind search) reads each journal record once; CanRewind per candidate
// reads the chain once per candidate (the walk before M4). Both counts are
// logged for the task report.
func TestRewindTargetsReadEachRecordOnce(t *testing.T) {
	const points = 128
	mb := NewMemBackend()
	c := &journalReadCounter{Backend: mb}
	s := mustOpen(t, c)
	for h := int64(0); h <= points; h++ {
		retentionStep(t, s, h)
		mustPersist(t, s, h)
	}
	c.reads = 0
	for h := int64(points); h >= 0; h-- {
		must(t, s.CanRewind(h))
	}
	perCandidate := c.reads

	c.reads = 0
	w, err := s.RewindTargets()
	must(t, err)
	for h := int64(points); h >= 0; h-- {
		if _, _, err := w.Check(h); err != nil {
			t.Fatal(err)
		}
	}
	once := c.reads
	t.Logf("deciding %d candidates: %d journal reads with CanRewind per candidate, %d with one walk", points+1, perCandidate, once)
	if once != points {
		t.Fatalf("one walk read %d journal keys, want %d (one per record above the lowest candidate)", once, points)
	}
	if perCandidate != points*(points+1)/2 {
		t.Fatalf("the per-candidate walks read %d keys, want %d", perCandidate, points*(points+1)/2)
	}
}

// TestRewindTargetsRefuseAfterTheStoreMoved: a walk taken before a persist
// or a rewind does not answer for the moved store.
func TestRewindTargetsRefuseAfterTheStoreMoved(t *testing.T) {
	s := mustOpen(t, NewMemBackend())
	buildChain(t, s, []int64{0, 1, 2})
	w, err := s.RewindTargets()
	must(t, err)
	buildChain(t, s, []int64{3})
	if _, _, err := w.Check(1); err == nil {
		t.Fatal("a walk of E=2 answered after a persist at 3")
	}
}

func TestRewindTargetsRefuseReplacedBranchAtSameHeight(t *testing.T) {
	s := mustOpen(t, NewMemBackend())
	buildChain(t, s, []int64{0, 1, 2})
	w, err := s.RewindTargets()
	must(t, err)
	_, _, err = w.Check(1)
	must(t, err)
	_, _, _, err = s.PrepareRewind(0)
	must(t, err)
	must(t, s.CommitRewind(0, nil))
	buildChain(t, s, []int64{1, 2})
	if _, _, err := w.Check(1); err == nil {
		t.Fatal("walker returned cached roots after branch replacement")
	}
}

// flakyJournal fails the next fails reads of EU keys with a backend error.
type flakyJournal struct {
	Backend
	fails int
}

func (f *flakyJournal) GetOptional(key []byte) ([]byte, bool, error) {
	if bytes.HasPrefix(key, common.EVMUndoDBPrefix[:]) && f.fails > 0 {
		f.fails--
		return nil, false, errors.New("injected read error")
	}
	return f.Backend.GetOptional(key)
}

// TestRewindTargetsRetryATransientReadError (fix round 1, item 8): a failed
// journal read is retried once; a read that fails twice is returned as a
// read error - not a refusal, not structural - and is not remembered: the
// next Check reads again and reaches the same targets.
func TestRewindTargetsRetryATransientReadError(t *testing.T) {
	f := &flakyJournal{Backend: NewMemBackend()}
	s := mustOpen(t, f)
	for h := int64(0); h <= 10; h++ {
		retentionStep(t, s, h)
		mustPersist(t, s, h)
	}
	want, _, err := s.RootAt(5)
	must(t, err)

	w, err := s.RewindTargets()
	must(t, err)
	f.fails = 1
	if got, _, err := w.Check(5); err != nil || got != want {
		t.Fatalf("one failed read: %x, %v - want the retry to reach %x", got, err, want)
	}

	w, err = s.RewindTargets()
	must(t, err)
	f.fails = 2
	_, _, err = w.Check(5)
	if err == nil || errors.Is(err, ErrRewindRefused) || errors.Is(err, ErrJournalStructure) {
		t.Fatalf("two failed reads: %v, want a read error that is neither a refusal nor structural", err)
	}
	if got, _, err := w.Check(5); err != nil || got != want {
		t.Fatalf("after the read error: %x, %v - the failure was remembered", got, err)
	}
}

// TestRewindTargetsStructuralStop (fix round 1, item 5): a damaged record on
// the walk is a refusal (the node's rewind still refuses it) AND marked
// ErrJournalStructure; a target outside [F, E] or one the walk passed is a
// refusal only.
func TestRewindTargetsStructuralStop(t *testing.T) {
	mb := NewMemBackend()
	s := mustOpen(t, mb)
	for h := int64(0); h <= 10; h++ {
		retentionStep(t, s, h)
		mustPersist(t, s, h)
	}
	w, err := s.RewindTargets()
	must(t, err)
	if _, _, err := w.Check(11); !errors.Is(err, ErrRewindRefused) || errors.Is(err, ErrJournalStructure) {
		t.Fatalf("above E: %v", err)
	}
	tamper(t, mb, nil, [][]byte{journalKey(7, 0)})
	w, err = s.RewindTargets()
	must(t, err)
	_, _, err = w.Check(3)
	if !errors.Is(err, ErrRewindRefused) || !errors.Is(err, ErrJournalStructure) {
		t.Fatalf("a missing record: %v, want a structural refusal", err)
	}
	if err := s.CanRewind(3); !errors.Is(err, ErrRewindRefused) {
		t.Fatalf("CanRewind over a missing record: %v", err)
	}
}
