package stateDB

// The naive reference of the compact sparse Merkle tree: Root(S, d) of
// design sec. 1, computed literally by recursion over the whole set. It
// shares nothing with UpdateTree but the hash primitives the specification
// names (LeafHash, InnerHash); bits are read here by their own expression.
// It is the generator of testdata/smt_vectors.json and the oracle of the
// property tests, and cmd/checkEVMState recomputes roots with it.

import (
	"bytes"
	"sort"

	"github.com/qwid-org/qwid-node/common"
)

type referencePair struct{ path, value common.Hash }

// ReferenceRoot is Root(S, 0) for S = the pairs of the map whose value is
// not zero (zero = delete: a zero value is not in the set).
func ReferenceRoot(t TreeTags, pairs map[common.Hash]common.Hash) common.Hash {
	set := make([]referencePair, 0, len(pairs))
	for p, v := range pairs {
		if v == (common.Hash{}) {
			continue
		}
		set = append(set, referencePair{p, v})
	}
	sort.Slice(set, func(i, j int) bool { return bytes.Compare(set[i].path[:], set[j].path[:]) < 0 })
	return referenceRootAt(t, set, 0)
}

// referenceRootAt is Root(S, d): EMPTY for no element, leaf(path, V) for
// one, whatever d is, otherwise inner(Root(S0, d+1), Root(S1, d+1)) with
// S0/S1 the elements whose bit d is 0/1.
func referenceRootAt(t TreeTags, set []referencePair, d int) common.Hash {
	switch len(set) {
	case 0:
		return common.Hash{}
	case 1:
		return LeafHash(t, set[0].path, set[0].value)
	}
	var s0, s1 []referencePair
	for _, e := range set {
		if (e.path[d/8]>>(7-uint(d%8)))&1 == 0 {
			s0 = append(s0, e)
		} else {
			s1 = append(s1, e)
		}
	}
	return InnerHash(t, referenceRootAt(t, s0, d+1), referenceRootAt(t, s1, d+1))
}
