package blocks

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/database"
)

// TestStateCommitNamesItsBlock (HOSTSUPPLY-08): SC+h is the state root and
// the hash of the block stored at h. A persist point with no block stored
// is refused; a rewind target whose block index names another block is a
// contradiction, one with no block stored is no target; an old 32-byte
// marker asks for a fresh database.
func TestStateCommitNamesItsBlock(t *testing.T) {
	defer account.TakeWriterForTest()()

	withBalanceTestDB(t)
	InitStateDB()
	defer account.BindStoreForTest(State.Native())()
	a := [common.AddressLength]byte{5}
	account.SetBalance(a, 1)
	if err := PersistState(0); err == nil || stored(t, stateCommitKey(0)) {
		t.Fatalf("a persist point with no block stored was accepted: %v", err)
	}
	for h := int64(0); h <= 2; h++ {
		account.SetBalance(a, h+1)
		indexTestBlock(t, h)
		if err := PersistState(h); err != nil {
			t.Fatal(err)
		}
	}
	index := append(common.BlockByHeightDBPrefix[:], common.GetByteInt64(1)...)
	sc, bh := storedValue(t, stateCommitKey(1)), storedValue(t, index)
	if len(sc) != 2*common.HashLength || !bytes.Equal(sc[common.HashLength:], bh) {
		t.Fatalf("SC+1 %x does not name the block %x stored at 1", sc, bh)
	}
	if err := CanRewindState(1); err != nil {
		t.Fatal(err)
	}
	put := func(k, v []byte) {
		t.Helper()
		if err := database.MainDB.Put(k, v); err != nil {
			t.Fatal(err)
		}
	}
	otherRoot := func(m []byte) []byte {
		m = bytes.Clone(m)
		m[0] ^= 1
		return m
	}

	put(stateCommitKey(1), otherRoot(sc))
	if err := CanRewindState(1); !errors.Is(err, ErrStateCommitMismatch) {
		t.Fatalf("a target whose marker holds another root: %v", err)
	}
	put(stateCommitKey(1), sc)

	other := bytes.Clone(bh)
	other[0] ^= 1
	put(index, other)
	if err := CanRewindState(1); !errors.Is(err, ErrStateCommitMismatch) {
		t.Fatalf("a target whose block index names another block: %v", err)
	}
	if err := RewindState(1); !errors.Is(err, ErrStateCommitMismatch) || State.Height() != 2 {
		t.Fatalf("rewind to a target naming another block: %v, E = %d", err, State.Height())
	}

	if err := database.MainDB.Delete(index); err != nil {
		t.Fatal(err)
	}
	if err := CanRewindState(1); !errors.Is(err, stateDB.ErrRewindRefused) {
		t.Fatalf("a target with no block stored: %v", err)
	}

	put(index, bh)
	put(stateCommitKey(1), sc[:common.HashLength])
	err := CanRewindState(1)
	if !errors.Is(err, ErrStateCommitMismatch) || !strings.Contains(err.Error(), "delete the blockchain database") {
		t.Fatalf("an old 32-byte marker: %v", err)
	}

	tip := append(common.BlockByHeightDBPrefix[:], common.GetByteInt64(2)...)
	tipHash := storedValue(t, tip)
	if err := VerifyStateCommit(2); err != nil {
		t.Fatal(err)
	}
	tipSC := storedValue(t, stateCommitKey(2))
	put(stateCommitKey(2), otherRoot(tipSC))
	if err := VerifyStateCommit(2); err == nil || !strings.Contains(err.Error(), "does not match its commit marker") {
		t.Fatalf("the live state under a marker of another root: %v", err)
	}
	put(stateCommitKey(2), tipSC)
	tipHash[0] ^= 1
	put(tip, tipHash)
	if err := VerifyStateCommit(2); !errors.Is(err, ErrStateCommitMismatch) {
		t.Fatalf("the live state under another block: %v", err)
	}
}
