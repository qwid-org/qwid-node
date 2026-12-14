package blocks

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/database"
)

func TestStateRewindRestoresAllRecordsAndMirrors(t *testing.T) {
	defer account.TakeWriterForTest()()

	withBalanceTestDB(t)
	InitStateDB()
	defer account.BindStoreForTest(State.Native())()
	a, token := [common.AddressLength]byte{7}, [common.AddressLength]byte{3}
	for h := int64(0); h < 4; h++ {
		account.SetBalance(a, h+1)
		account.RecordSchemeBreak(h + 1)
		account.SetLiquidity(token, a, account.Pool{CoinPool: 5000 + h, TokenPool: 5000 + h, TotalShares: 5000 + h}, 4000+h)
		account.SetStakingEntryForTest(6, account.StakingEntry{Staker: a, Stake: 100 + h})
		indexTestBlock(t, h)
		if err := PersistState(h); err != nil {
			t.Fatal(err)
		}
	}
	walk, err := NewStateRewindTargets()
	if err != nil {
		t.Fatal(err)
	}
	if err := walk.Check(1); err != nil {
		t.Fatal(err)
	}
	want, err := StateRootAt(1)
	if err != nil {
		t.Fatal(err)
	}
	if err := RewindState(1); err != nil {
		t.Fatal(err)
	}
	root, err := ComputeStateRoot()
	if err != nil || root != want || account.Totals().Balances != 2 || account.GetShares(token, a) != 4001 || account.GetDelegated(6).Total != 101 || len(account.SchemeBreaks()) != 2 {
		t.Fatalf("rewound record or root mismatch: root %x, want %x, err %v", root, want, err)
	}
	for h := int64(2); h <= 3; h++ {
		if _, ok := account.TotalsAt(h); ok {
			t.Fatalf("retained NW at %d", h)
		}
		if _, ok, err := database.MainDB.GetOptional(stateCommitKey(h)); ok || err != nil {
			t.Fatalf("SC at %d: %t %v", h, ok, err)
		}
	}
	if err := PersistState(2); err != nil {
		t.Fatal(err)
	}
	if err := database.MainDB.Put(stateCommitKey(2), make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	walk, err = NewStateRewindTargets()
	if err != nil {
		t.Fatal(err)
	}
	if err = walk.Check(2); !errors.Is(err, ErrStateCommitMismatch) {
		t.Fatalf("damaged marker accepted: %v", err)
	}
}

func TestFailedLiveBlockDiscardsStateWithoutBatch(t *testing.T) {
	defer account.TakeWriterForTest()()

	withBalanceTestDB(t)
	recorder := new(persistRecorder)
	defer WrapStateBackendForTest(func(b stateDB.Backend) stateDB.Backend { recorder.Backend = b; return recorder })()
	InitStateDB()
	defer account.BindStoreForTest(State.Native())()
	provider := [common.AddressLength]byte{3}
	account.SetBalance(provider, 31)
	indexTestBlock(t, 0)
	if err := PersistState(0); err != nil {
		t.Fatal(err)
	}
	account.SetBalance(provider, 61)
	account.SetShares([common.AddressLength]byte{15}, provider, 55)
	account.SetStakingEntryForTest(7, account.StakingEntry{Staker: provider, Stake: 15})
	writes := recorder.writes
	if err := RewindState(0); err != nil {
		t.Fatal(err)
	}
	if recorder.writes != writes || account.GetBalance(provider) != 31 || account.GetDelegated(7).Total != 0 || account.GetShares([common.AddressLength]byte{15}, provider) != 0 {
		t.Fatal("discard did not restore persisted state without a write")
	}
}

func TestConflictingMarkerPreservesDirtyOverlay(t *testing.T) {
	defer account.TakeWriterForTest()()

	withBalanceTestDB(t)
	InitStateDB()
	defer account.BindStoreForTest(State.Native())()
	a := [common.AddressLength]byte{1}
	for h := int64(0); h <= 1; h++ {
		account.SetBalance(a, h+7)
		indexTestBlock(t, h)
		if err := PersistState(h); err != nil {
			t.Fatal(err)
		}
	}
	account.SetBalance(a, 33)
	for _, h := range []int64{0, 1} {
		if err := database.MainDB.Put(stateCommitKey(h), []byte{1}); err != nil {
			t.Fatal(err)
		}
		if err := RewindState(h); !errors.Is(err, ErrStateCommitMismatch) {
			t.Fatalf("rewind to %d: %v", h, err)
		}
		if State.Height() != 1 || account.GetBalance(a) != 33 {
			t.Fatalf("rewind to %d changed the durable height or dirty balance", h)
		}
	}
}
