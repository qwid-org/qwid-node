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
	defer account.TakeWriterForTest()()

	withBalanceTestDB(t)
	reads := new(startupReads)
	defer WrapStateBackendForTest(func(b stateDB.Backend) stateDB.Backend { reads.Backend = b; return reads })()
	InitStateDB()
	defer account.BindStoreForTest(State.Native())()
	a := [common.AddressLength]byte{1}
	account.SetBalance(a, 75)
	account.SetStakingEntryForTest(7, account.StakingEntry{Staker: a, Stake: 200})
	count, stakers := 500, 50
	if heavyTests() {
		count, stakers = 50000, 5000
	}
	for i := 1; i <= count; i++ {
		var address [common.AddressLength]byte
		binary.BigEndian.PutUint64(address[12:], uint64(i))
		account.SetBalance(address, 1)
		if i <= stakers {
			account.SetStakingEntryForTest(7, account.StakingEntry{Staker: address, Stake: 1})
		}
	}
	indexTestBlock(t, 0)
	if err := PersistState(0); err != nil {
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
	if account.Totals().Balances != 75+int64(count) || account.GetDelegated(7).Total != 200+int64(stakers) || account.GetBalance(a) != 75 {
		t.Fatal("startup did not reopen the committed tip")
	}
}
