package blocks

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
)

type startupReads struct {
	stateDB.Backend
	nativeGets, nativeScans int
}

func (s *startupReads) GetOptional(k []byte) ([]byte, bool, error) {
	if bytes.HasPrefix(k, common.NativeValueDBPrefix[:]) {
		s.nativeGets++
	}
	return s.Backend.GetOptional(k)
}
func (s *startupReads) KeysAfter(prefix, after []byte, limit int) ([][]byte, error) {
	if bytes.HasPrefix(prefix, common.NativeValueDBPrefix[:]) {
		s.nativeScans++
	}
	return s.Backend.KeysAfter(prefix, after, limit)
}

func TestStartupReadsBoundedKeySet(t *testing.T) {
	withBalanceTestDB(t)
	reads := new(startupReads)
	defer WrapStateBackendForTest(func(b stateDB.Backend) stateDB.Backend { reads.Backend = b; return reads })()
	InitStateDB()
	defer account.UseStoreImplForTest(State.Native())()
	a := [20]byte{1}
	account.SetBalance(a, 75)
	account.SetStakingEntryForTest(7, account.StakingEntry{Staker: a, Stake: 200})
	if err := PersistState(0); err != nil {
		t.Fatal(err)
	}
	// Fill an unrelated key range to detect a startup scan. Extra local
	// histories have no effect on the committed roots or mirrors.
	puts := make([]stateDB.KV, 50000)
	for i := range puts {
		var key [20]byte
		binary.BigEndian.PutUint64(key[12:], uint64(i+1))
		k := append(append(append([]byte{}, common.NativeValueDBPrefix[:]...), account.TypeHistoryCounters), key[:]...)
		puts[i] = stateDB.KV{Key: k, Value: account.EncodeCounters(account.Counters{Sent: 1})}
	}
	if err := reads.Backend.Write("test local history", puts, nil); err != nil {
		t.Fatal(err)
	}
	account.SetBalance(a, 99)
	reads.nativeGets, reads.nativeScans = 0, 0
	InitStateDB()
	if reads.nativeGets != 257 || reads.nativeScans != 0 {
		t.Fatalf("startup native gets=%d scans=%d", reads.nativeGets, reads.nativeScans)
	}
	if err := VerifyStateCommit(0); err != nil {
		t.Fatal(err)
	}
	if account.Totals().Balances != 75 || account.GetDelegated(7).Total != 200 || account.GetBalance(a) != 75 {
		t.Fatal("startup did not reopen the committed tip")
	}
}
