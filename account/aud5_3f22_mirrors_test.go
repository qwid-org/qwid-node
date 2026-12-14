package account_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
)

type mirrorReads struct {
	account.KV
	gets int
}

func (c *mirrorReads) Get(t byte, key []byte) ([]byte, bool, error) {
	c.gets++
	return c.KV.Get(t, key)
}

func TestReloadMirrorsReads257Keys(t *testing.T) {
	defer account.TakeWriterForTest()()

	s, err := stateDB.OpenStore(stateDB.NewMemBackend())
	if err != nil {
		t.Fatal(err)
	}
	c := &mirrorReads{KV: s.Native()}
	defer account.BindStoreForTest(c)()
	if c.gets != 257 {
		t.Fatalf("binding read %d keys", c.gets)
	}
	a := [common.AddressLength]byte{9}
	account.SetBalance(a, 700)
	account.SetStakingEntryForTest(7, account.StakingEntry{Staker: a, Stake: 200})
	account.RecordSchemeBreak(6)
	if err := s.Persist(0, nil, nil); err != nil {
		t.Fatal(err)
	}
	want := account.Totals()
	for i := 0; i < 2; i++ {
		account.SetBalance(a, 77)
		account.SetStakingEntryForTest(7, account.StakingEntry{Staker: a, Stake: 300})
		account.RecordSchemeBreak(7)
		if i == 0 {
			err = s.Discard()
		} else {
			if err = s.Persist(1, nil, nil); err != nil {
				t.Fatal(err)
			}
			if _, _, _, err = s.PrepareRewind(0); err != nil {
				t.Fatal(err)
			}
			err = s.CommitRewind(0, nil)
		}
		if err != nil {
			t.Fatal(err)
		}
		c.gets = 0
		account.ReloadMirrors()
		if got := account.Totals(); got != want || account.GetDelegated(7).Total != 200 || !reflect.DeepEqual(account.SchemeBreaks(), []int64{6}) || c.gets != 257 {
			t.Fatalf("reload %d: totals %+v, reads %d", i, got, c.gets)
		}
	}
}
func TestCorruptValueIsLocalFault(t *testing.T) {
	s, err := stateDB.OpenStore(stateDB.NewMemBackend())
	if err != nil {
		t.Fatal(err)
	}
	defer account.BindStoreForTest(s.Native())()
	a := [common.AddressLength]byte{2}
	if err = s.Native().Put(account.TypeAccount, a[:], []byte{0xff}); err != nil {
		t.Fatal(err)
	}
	defer func() {
		v := recover()
		e, ok := v.(error)
		if !ok || !errors.As(e, new(common.StorageError)) {
			t.Fatalf("unexpected fault %v", v)
		}
	}()
	account.GetAccount(a, 0)
}
