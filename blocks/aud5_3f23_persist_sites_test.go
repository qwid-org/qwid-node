package blocks

import (
	"bytes"
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/database"
)

type persistRecorder struct {
	writes int
	stateDB.Backend
	commits [][]stateDB.KV
	fail    bool
}

func (p *persistRecorder) Write(tag string, puts []stateDB.KV, deletes [][]byte) error {
	p.writes++
	if tag == stateDB.PersistBatchTag {
		p.commits = append(p.commits, puts)
		if p.fail {
			return errors.New("injected persist failure")
		}
	}
	return p.Backend.Write(tag, puts, deletes)
}

func TestPersistSiteWritesStateAndViewTogether(t *testing.T) {
	defer account.TakeWriterForTest()()

	withBalanceTestDB(t)
	recorder := new(persistRecorder)
	defer WrapStateBackendForTest(func(b stateDB.Backend) stateDB.Backend { recorder.Backend = b; return recorder })()
	InitStateDB()
	defer account.BindStoreForTest(State.Native())()
	a := [common.AddressLength]byte{8}
	account.SetBalance(a, 17)
	want, err := ComputeStateRoot()
	if err != nil {
		t.Fatal(err)
	}
	indexTestBlock(t, 0)
	StorePersistPoint(0)
	if len(recorder.commits) != 1 {
		t.Fatalf("%d commits", len(recorder.commits))
	}
	puts := recorder.commits[0]
	if !bytes.Equal(puts[len(puts)-1].Key, stateCommitKey(0)) || !bytes.Equal(puts[len(puts)-1].Value[:common.HashLength], want[:]) {
		t.Fatal("SC is not the final record")
	}
	if totals, ok := account.TotalsAt(0); !ok || totals.Balances != 17 {
		t.Fatalf("NW totals %+v, found %t", totals, ok)
	}
	for _, prefix := range [][2]byte{{'A', 'C'}, {'S', 'A'}, {'D', 'A'}} {
		keys, err := database.MainDB.LoadAllKeys(prefix[:])
		if err != nil || len(keys) > 0 {
			t.Fatalf("snapshot %s: %x %v", prefix, keys, err)
		}
	}
	recorder.fail = true
	account.SetBalance(a, 25)
	indexTestBlock(t, 1)
	if err := PersistState(1); err == nil {
		t.Fatal("failed write accepted")
	}
	if totals, ok := account.TotalsAt(1); ok {
		t.Fatalf("NW survived a failed batch: %+v", totals)
	}
	if got, _ := database.MainDB.Get(stateCommitKey(1)); len(got) != 0 {
		t.Fatal("SC survived a failed batch")
	}
	if raw, ok, err := recorder.GetOptional(append(append(append([]byte{}, common.NativeValueDBPrefix[:]...), account.TypeAccount), a[:]...)); err != nil || !ok || !bytes.Equal(raw, account.EncodeAccount(account.Account{Address: a, Balance: 17})) {
		t.Fatalf("durable balance changed: %x %v", raw, err)
	}
}

func TestStateRootIsTwoSections(t *testing.T) {
	defer account.TakeWriterForTest()()

	withBalanceTestDB(t)
	InitStateDB()
	account.SetBalance([common.AddressLength]byte{1}, 17)
	evm, err := State.EVMRoot()
	if err != nil {
		t.Fatal(err)
	}
	native, err := State.NativeRoot()
	if err != nil {
		t.Fatal(err)
	}
	got, err := ComputeStateRoot()
	if err != nil || got != StateRootOf(native, evm) {
		t.Fatalf("state root %x, expected %x: %v", got, StateRootOf(native, evm), err)
	}
}
