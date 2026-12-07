package stateDB

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// Audit 2026-11-12 F-EVM-01: keccak preimages are not EVM state. AddPreimage
// keeps nothing: the root, the overlay and the next persist batch are those
// of a state that never saw it.
func TestPreimagesAreNotState(t *testing.T) {
	sa := CreateStateDB()
	before, err := sa.EVMRoot()
	if err != nil {
		t.Fatal(err)
	}
	sa.AddPreimage(common.Hash{1}, []byte("preimage-bytes"))
	after, err := sa.EVMRoot()
	if err != nil {
		t.Fatal(err)
	}
	if after != before || after != EmptyRoot {
		t.Fatalf("a preimage changed the EVM root: %x -> %x", before, after)
	}
	if st := sa.Stats(); st != (StoreStats{}) {
		t.Fatalf("a preimage reached the overlay: %+v", st)
	}
}
