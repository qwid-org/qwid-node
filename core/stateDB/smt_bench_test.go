package stateDB

// T7 at the tree level: the cost of changing 10 leaves of a tree of n leaves
// in a memory node store. Hashes and node reads/writes are counted, not
// timed, so the logarithmic bound is asserted without a time threshold.

import (
	"encoding/binary"
	"math"
	"sync"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

type benchTree struct {
	ns    *memNodeStore
	root  Ref
	paths []common.Hash
}

var (
	benchTreesMu sync.Mutex
	benchTrees   = map[int]*benchTree{}
)

func benchValue(i uint64) common.Hash {
	var v common.Hash
	binary.BigEndian.PutUint64(v[24:], i+1)
	v[0] = 0xAA
	return v
}

// benchTreeOf is newBenchTree(n), built once per process for the benchmarks.
func benchTreeOf(tb testing.TB, n int) *benchTree {
	benchTreesMu.Lock()
	defer benchTreesMu.Unlock()
	if bt, ok := benchTrees[n]; ok {
		return bt
	}
	bt := newBenchTree(tb, n)
	benchTrees[n] = bt
	return bt
}

// newBenchTree builds a storage tree of n leaves, keys the 8-byte big-endian
// indices 0..n-1.
func newBenchTree(tb testing.TB, n int) *benchTree {
	bt := &benchTree{ns: newMemNodeStore(), paths: make([]common.Hash, n)}
	cs := make([]Change, n)
	for i := range cs {
		bt.paths[i] = PathOf(binary.BigEndian.AppendUint64(nil, uint64(i)))
		cs[i] = set(bt.paths[i], benchValue(uint64(i)))
	}
	bt.root = mustUpdate(tb, StorageTreeTags, bt.ns, Ref{}, cs...)
	return bt
}

// tenChanges overwrites 10 leaves spread over the tree, with values that
// differ per round.
func tenChanges(bt *benchTree, round uint64) []Change {
	n := uint64(len(bt.paths))
	cs := make([]Change, 10)
	for j := uint64(0); j < 10; j++ {
		idx := (round*10 + j) * 7919 % n
		cs[j] = set(bt.paths[idx], benchValue(n+round*10+j))
	}
	return cs
}

func benchmarkTreeUpdate10(b *testing.B, n int) {
	bt := benchTreeOf(b, n)
	ns := bt.ns.clone()
	root := bt.root
	ResetTreeHashCount()
	ns.resetCounters()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var err error
		root, err = UpdateTree(StorageTreeTags, ns, root, tenChanges(bt, uint64(i)))
		if err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	per := float64(b.N) * 10
	b.ReportMetric(float64(TreeHashCount())/per, "hashes/leaf")
	b.ReportMetric(float64(ns.reads)/per, "reads/leaf")
	b.ReportMetric(float64(ns.writes)/per, "writes/leaf")
	b.ReportMetric(float64(ns.deletes)/per, "deletes/leaf")
}

func BenchmarkTreeUpdate10Of1e3(b *testing.B) { benchmarkTreeUpdate10(b, 1_000) }
func BenchmarkTreeUpdate10Of1e5(b *testing.B) { benchmarkTreeUpdate10(b, 100_000) }
func BenchmarkTreeUpdate10Of1e6(b *testing.B) { benchmarkTreeUpdate10(b, 1_000_000) }

// TestTreeUpdateHashCountIsLogarithmic: changing 10 leaves of a tree of n
// leaves costs at most 10 * (log2(n) + 4) + 16 hashes, over several rounds.
func TestTreeUpdateHashCountIsLogarithmic(t *testing.T) {
	for _, n := range []int{1_000, 100_000, 1_000_000} {
		if n == 1_000_000 && testing.Short() {
			t.Logf("10^6 leaves skipped under -short")
			continue
		}
		bt := newBenchTree(t, n) // not cached: the 10^6 tree is freed after its case
		ns, root := bt.ns, bt.root
		bound := uint64(10*(math.Log2(float64(n))+4) + 16)
		var worst, total uint64
		const rounds = 20
		for round := uint64(0); round < rounds; round++ {
			ResetTreeHashCount()
			ns.resetCounters()
			root = mustUpdate(t, StorageTreeTags, ns, root, tenChanges(bt, round)...)
			c := TreeHashCount()
			total += c
			if c > worst {
				worst = c
			}
			if c > bound {
				t.Fatalf("n=%d round %d: %d hashes, bound %d", n, round, c, bound)
			}
		}
		t.Logf("n=%d: 10 changes cost at most %d hashes (mean %.1f), bound %d; last round %d reads, %d writes",
			n, worst, float64(total)/rounds, bound, ns.reads, ns.writes)
	}
}

// TestTreeInsertDeleteHashCountIsLogarithmic: at fixed size n, inserting 10
// new leaves (the push-down path) and deleting them again (the collapse
// path) each cost at most 10 * (log2(n) + 4) + 16 hashes, and the delete
// restores the root.
func TestTreeInsertDeleteHashCountIsLogarithmic(t *testing.T) {
	for _, n := range []int{1_000, 100_000, 1_000_000} {
		if n == 1_000_000 && testing.Short() {
			t.Logf("10^6 leaves skipped under -short")
			continue
		}
		bt := newBenchTree(t, n)
		ns, root := bt.ns, bt.root
		bound := uint64(10*(math.Log2(float64(n))+4) + 16)
		var worstIns, worstDel uint64
		const rounds = 20
		for round := 0; round < rounds; round++ {
			ins := make([]Change, 10)
			dels := make([]Change, 10)
			for j := range ins {
				p := PathOf(binary.BigEndian.AppendUint64(nil, uint64(n+round*10+j)))
				ins[j], dels[j] = set(p, benchValue(uint64(j))), del(p)
			}
			ResetTreeHashCount()
			grown := mustUpdate(t, StorageTreeTags, ns, root, ins...)
			if c := TreeHashCount(); c > bound {
				t.Fatalf("n=%d round %d: 10 inserts cost %d hashes, bound %d", n, round, c, bound)
			} else if c > worstIns {
				worstIns = c
			}
			ResetTreeHashCount()
			back := mustUpdate(t, StorageTreeTags, ns, grown, dels...)
			if c := TreeHashCount(); c > bound {
				t.Fatalf("n=%d round %d: 10 deletes cost %d hashes, bound %d", n, round, c, bound)
			} else if c > worstDel {
				worstDel = c
			}
			if back != root {
				t.Fatalf("n=%d round %d: deleting the inserted leaves did not restore the root", n, round)
			}
		}
		t.Logf("n=%d: 10 inserts cost at most %d hashes, 10 deletes at most %d, bound %d", n, worstIns, worstDel, bound)
	}
}
