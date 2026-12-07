package stateDB

import (
	"encoding/binary"
	"math/rand"
	"sync"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// checkAgainstReference: the root equals ReferenceRoot of pairs, the store
// holds exactly the nodes reachable from it, and (fresh) equals the store
// of a tree built in one batch from pairs.
func checkAgainstReference(t *testing.T, tags TreeTags, ns *memNodeStore, root Ref, pairs map[common.Hash]common.Hash, fresh bool, ctx string, args ...any) {
	t.Helper()
	if got, want := root.RootHash(), ReferenceRoot(tags, pairs); got != want {
		t.Fatalf(ctx+": root %x, reference %x", append(args, got, want)...)
	}
	if err := checkReachable(tags, ns, root); err != nil {
		t.Fatalf(ctx+": %v", append(args, err)...)
	}
	if fresh {
		want, wantRoot := buildFresh(t, tags, pairs)
		if wantRoot != root {
			t.Fatalf(ctx+": root reference differs from a fresh build", args...)
		}
		if d := storeDiff(want, ns); d != "" {
			t.Fatalf(ctx+": store differs from a fresh build: %s", append(args, d)...)
		}
	}
}

var (
	sharedPrefixOnce sync.Once
	sharedPair32     [2][]byte // two keys whose paths share at least 32 leading bits
	sharedTriple20   [3][]byte // three keys whose paths share at least 20 leading bits
)

// searchSharedPrefixKeys finds, by search (the path is a hash of the key),
// count 8-byte keys whose paths share their first bits bits.
func searchSharedPrefixKeys(bits, count int) [][]byte {
	buckets := map[uint64][][]byte{}
	for i := uint64(0); ; i++ {
		key := binary.BigEndian.AppendUint64(nil, i)
		p := PathOf(key)
		prefix := binary.BigEndian.Uint64(p[:8]) >> (64 - uint(bits))
		buckets[prefix] = append(buckets[prefix], key)
		if len(buckets[prefix]) == count {
			return buckets[prefix]
		}
	}
}

func sharedPrefixKeys() {
	sharedPrefixOnce.Do(func() {
		copy(sharedPair32[:], searchSharedPrefixKeys(32, 2))
		copy(sharedTriple20[:], searchSharedPrefixKeys(20, 3))
	})
}

func sharedBits(a, b common.Hash) int {
	for i := 0; i < 256; i++ {
		if PathBit(a, i) != PathBit(b, i) {
			return i
		}
	}
	return 256
}

// TestLongSharedPrefixKeys: keys found by search whose paths share 32 (and,
// three of them, 20) leading bits: the tree matches the reference, holds a
// chain down to the split, and deleting one collapses the chain.
func TestLongSharedPrefixKeys(t *testing.T) {
	sharedPrefixKeys()
	a, b := PathOf(sharedPair32[0]), PathOf(sharedPair32[1])
	if sharedBits(a, b) < 32 {
		t.Fatalf("search returned paths sharing %d bits", sharedBits(a, b))
	}
	pairs := randomPairs("long", 20)
	pairs[a], pairs[b] = vectorHash("long/a", 0), vectorHash("long/b", 0)
	for i, k := range sharedTriple20 {
		pairs[PathOf(k)] = vectorHash("long/t", i)
	}
	ns, root := buildFresh(t, StorageTreeTags, pairs)
	checkAgainstReference(t, StorageTreeTags, ns, root, pairs, false, "built")
	split := sharedBits(a, b)
	if _, _, ok, _ := ns.GetNode(uint16(split), a); !ok {
		t.Fatalf("no node at the split depth %d", split)
	}
	n := len(ns.nodes)
	root = mustUpdate(t, StorageTreeTags, ns, root, del(b))
	delete(pairs, b)
	checkAgainstReference(t, StorageTreeTags, ns, root, pairs, true, "after deleting one of the pair")
	if len(ns.nodes) > n-(split-8) {
		t.Fatalf("deleting one of a pair sharing %d bits removed only %d nodes", split, n-len(ns.nodes))
	}
}

// propertyPool is the key pool of the random property test: random paths,
// paths found by search sharing long prefixes, and constructed paths
// sharing 0, 9, 200 and 255 bits.
func propertyPool(r *rand.Rand, n int) []common.Hash {
	sharedPrefixKeys()
	var pool []common.Hash
	for i := 0; i < n; i++ {
		var k [8]byte
		r.Read(k[:])
		pool = append(pool, PathOf(k[:]))
	}
	for _, k := range sharedPair32 {
		pool = append(pool, PathOf(k))
	}
	for _, k := range sharedTriple20 {
		pool = append(pool, PathOf(k))
	}
	for _, s := range []int{0, 9, 200, 255} {
		a, b := pathSharing(s)
		pool = append(pool, a, b)
	}
	return pool
}

func randomValue(r *rand.Rand) common.Hash {
	var v common.Hash
	r.Read(v[:])
	if v == (common.Hash{}) {
		v[0] = 1
	}
	return v
}

// TestTreeRandomOpsAgainstReference (T1, tree level): thousands of random
// sets, overwrites, sets to zero, deletes (of held and absent paths) and
// rewrites of the held value, in batches of random size, on several seeds;
// after every batch the root equals the reference and the store holds
// exactly the reachable nodes, equal to a fresh build. Finally the same set
// built leaf by leaf in a shuffled order gives the same root and store.
func TestTreeRandomOpsAgainstReference(t *testing.T) {
	for _, seed := range []int64{1, 2, 3, 20261206, 987654321} {
		seed := seed
		t.Run("", func(t *testing.T) {
			r := rand.New(rand.NewSource(seed))
			tags := StorageTreeTags
			if seed%2 == 0 {
				tags = ContractTreeTags
			}
			pool := propertyPool(r, 300)
			pairs := map[common.Hash]common.Hash{}
			ns := newMemNodeStore()
			var root Ref
			ops, batchNo := 0, 0
			for ops < 4000 {
				size := 1 + r.Intn(40)
				named := map[common.Hash]bool{}
				var cs []Change
				for len(cs) < size {
					p := pool[r.Intn(len(pool))]
					if named[p] {
						continue
					}
					named[p] = true
					v, held := pairs[p]
					switch k := r.Intn(10); {
					case k < 5: // set (insert or overwrite)
						v = randomValue(r)
						cs = append(cs, set(p, v))
						pairs[p] = v
					case k < 6: // set to zero
						cs = append(cs, set(p, common.Hash{}))
						delete(pairs, p)
					case k < 9: // delete (held or absent)
						cs = append(cs, del(p))
						delete(pairs, p)
					default: // rewrite the held value (no-op), or insert
						if !held {
							v = randomValue(r)
							pairs[p] = v
						}
						cs = append(cs, set(p, v))
					}
				}
				ops += len(cs)
				batchNo++
				var err error
				root, err = UpdateTree(tags, ns, root, cs)
				if err != nil {
					t.Fatalf("seed %d batch %d: %v", seed, batchNo, err)
				}
				checkAgainstReference(t, tags, ns, root, pairs, true, "seed %d batch %d", seed, batchNo)
			}
			// The final set, leaf by leaf in a shuffled order.
			var final []Change
			for p, v := range pairs {
				final = append(final, set(p, v))
			}
			r.Shuffle(len(final), func(i, j int) { final[i], final[j] = final[j], final[i] })
			other := newMemNodeStore()
			var oroot Ref
			for _, c := range final {
				oroot = mustUpdate(t, tags, other, oroot, c)
			}
			if oroot != root || storeDiff(ns, other) != "" {
				t.Fatalf("seed %d: shuffled leaf-by-leaf build differs from the history's tree", seed)
			}
			// Deleting everything leaves the empty root and no node.
			var all []Change
			for p := range pairs {
				all = append(all, del(p))
			}
			root = mustUpdate(t, tags, ns, root, all...)
			if root.Kind != RefEmpty || len(ns.nodes) != 0 {
				t.Fatalf("seed %d: deleting everything left root kind %d and %d nodes", seed, root.Kind, len(ns.nodes))
			}
		})
	}
}

// FuzzTreeAgainstReference: the input is a stream of 3-byte operations
// (kind, key index, value byte) over a small pool with crafted shared
// prefixes; kind 4 ends a batch. After every batch the root equals the
// reference and the store equals that of a tree built fresh from the pairs.
func FuzzTreeAgainstReference(f *testing.F) {
	f.Add([]byte{0, 1, 1, 0, 2, 2, 4, 0, 0, 3, 1, 0})
	f.Add([]byte{0, 40, 1, 0, 41, 2, 4, 0, 0, 3, 40, 0, 4, 0, 0, 2, 41, 0})
	f.Add([]byte{0, 36, 9, 0, 37, 8, 0, 38, 7, 4, 0, 0, 3, 37, 0, 1, 36, 5, 4, 0, 0, 3, 36, 0, 3, 38, 0})
	var pool []common.Hash
	for i := 0; i < 32; i++ {
		pool = append(pool, PathOf([]byte{byte(i)}))
	}
	for _, s := range []int{0, 1, 9, 100, 254, 255} {
		a, b := pathSharing(s)
		pool = append(pool, a, b)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		tags := StorageTreeTags
		ns := newMemNodeStore()
		pairs := map[common.Hash]common.Hash{}
		var root Ref
		var cs []Change
		named := map[common.Hash]bool{}
		batch := 0
		flush := func() {
			if len(cs) == 0 {
				return
			}
			batch++
			var err error
			root, err = UpdateTree(tags, ns, root, cs)
			if err != nil {
				t.Fatalf("batch %d: %v", batch, err)
			}
			checkAgainstReference(t, tags, ns, root, pairs, true, "batch %d", batch)
			cs, named = nil, map[common.Hash]bool{}
		}
		for i := 0; i+2 < len(data); i += 3 {
			kind, p := data[i]%5, pool[int(data[i+1])%len(pool)]
			if kind == 4 {
				flush()
				continue
			}
			if named[p] {
				flush()
			}
			named[p] = true
			v := vectorHash("fuzz", int(data[i+2]))
			switch kind {
			case 0, 1:
				cs = append(cs, set(p, v))
				pairs[p] = v
			case 2:
				cs = append(cs, set(p, common.Hash{}))
				delete(pairs, p)
			case 3:
				cs = append(cs, del(p))
				delete(pairs, p)
			}
		}
		flush()
	})
}
