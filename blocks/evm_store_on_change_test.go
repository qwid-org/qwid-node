package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
)

// TestPersistEVMStateEveryPoint (stage 2D; replaces TestCommitEVMStateIfChanged):
// every persist point writes the EVM batch, with or without contract
// activity, so the journal chain names every point and SC+h exists for
// each. A contract-free point adds one small journal record and the marker,
// never a copy of the state; a point at or below E is refused.
func TestPersistEVMStateEveryPoint(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	switchDB(t)

	if err := PersistEVMState(7); err != nil {
		t.Fatalf("PersistEVMState(7): %v", err)
	}
	var a common.Address
	a.ByteValue[0] = 0xAA
	StateMutex.Lock()
	State.SetNonce(a, 9)
	State.ResetTransient()
	StateMutex.Unlock()
	if err := PersistEVMState(8); err != nil {
		t.Fatalf("PersistEVMState(8): %v", err)
	}
	before := len(evmKeys(t))
	if err := PersistEVMState(9); err != nil {
		t.Fatalf("PersistEVMState(9): %v", err)
	}
	for _, h := range []int64{7, 8, 9} {
		if !stored(t, stateCommitKey(h)) {
			t.Fatalf("persist point %d has no SC marker", h)
		}
	}
	// A contract-free point: SC+9 and EU+9 are new, EM rewritten in place.
	if after := len(evmKeys(t)); after != before+2 {
		t.Fatalf("a contract-free persist point added %d keys, want 2 (SC and its journal record)", after-before)
	}
	if State.Height() != 9 {
		t.Fatalf("E = %d, want 9", State.Height())
	}
	if err := PersistEVMState(9); err == nil {
		t.Fatal("a second persist at E was accepted")
	}
	if _, found, err := database.MainDB.GetOptional(stateCommitKey(10)); err != nil || found {
		t.Fatalf("SC+10 exists (%v)", err)
	}
}
