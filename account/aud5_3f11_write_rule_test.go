package account

import (
	"bytes"
	"math"
	"math/rand"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

func TestTotalsBalancesFollowSetters(t *testing.T) {
	defer TakeWriterForTest()()

	UseMemStoreForTest()
	f := &nativeAccounts
	rng := rand.New(rand.NewSource(311))
	balances := map[[common.AddressLength]byte]int64{}
	for range 2000 {
		addr := [common.AddressLength]byte{byte(rng.Intn(80))}
		a, _ := f.account(addr)
		a.Balance = rng.Int63n(500)
		if err := f.store(a); err != nil {
			t.Fatal(err)
		}
		balances[addr] = a.Balance
		var sum int64
		for _, b := range balances {
			sum += b
		}
		if got := f.supplyTotals().Balances; got != sum {
			t.Fatalf("sum %d, want %d", got, sum)
		}
	}
	before := encodeFamilySnapshot(testRecords(f.kv))
	if err := f.store(Account{Address: [common.AddressLength]byte{255}, Balance: math.MaxInt64}); err == nil {
		t.Fatal("balance total overflow accepted")
	}
	if !bytes.Equal(before, encodeFamilySnapshot(testRecords(f.kv))) {
		t.Fatal("overflow changed account records")
	}
}

func TestBalanceSetterPreservesOtherBytes(t *testing.T) {
	defer TakeWriterForTest()()

	UseMemStoreForTest()
	f := &nativeAccounts
	a := Account{Address: [common.AddressLength]byte{41}, Balance: 20, RecoveryCommit: [common.AddressLength]byte{4}, SpareCommit: [common.AddressLength]byte{6}, PendingTransactionDelay: 12, PolicyPendingHeight: 19}
	if err := f.store(a); err != nil {
		t.Fatal(err)
	}
	before := encodeFamilySnapshot(testRecords(f.kv))
	writes := f.writes
	if err := f.store(a); err != nil || f.writes != writes {
		t.Fatalf("identical record produced writes %d, err %v", f.writes-writes, err)
	}
	a.Balance = 0
	if err := f.store(a); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.account(a.Address); !ok {
		t.Fatal("lost commitments with zero balance")
	}
	a.Balance = 20
	if err := f.store(a); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, encodeFamilySnapshot(testRecords(f.kv))) {
		t.Fatal("balance round trip changed record bytes")
	}
	addr := [common.AddressLength]byte{11}
	for _, balance := range []int64{5, 0} {
		if err := f.store(Account{Address: addr, Balance: balance}); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(before, encodeFamilySnapshot(testRecords(f.kv))) {
		t.Fatal("balance round trip left a default account")
	}
}

func TestNoOpSettersWriteNothing(t *testing.T) {
	defer TakeWriterForTest()()

	t.Cleanup(SnapshotStateForTest())
	ResetStateForTest()
	addr := [common.AddressLength]byte{22}
	for _, balance := range []int64{0, 55} {
		SetBalance(addr, balance)
		before, writes := AccountsSnapshotBytesForTest(), WritesForTest()
		SetBalance(addr, balance)
		if err := AddBalance(addr, 0); err != nil {
			t.Fatal(err)
		}
		if err := UpdateAccount(addr, 2, func(*Account) error {
			defer TakeWriterForTest()()
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if PromoteDuePolicies(200) != 0 || PruneRecoveryBinds(200) != 0 {
			t.Fatal("unexpected due items")
		}
		if !bytes.Equal(before, AccountsSnapshotBytesForTest()) || writes != WritesForTest() {
			t.Fatal("no-op changed account records")
		}
	}
}

func TestDefaultAccountHasNoRecord(t *testing.T) {
	defer TakeWriterForTest()()

	t.Cleanup(SnapshotStateForTest())
	ResetStateForTest()
	addr := [common.AddressLength]byte{18}
	SetBalance(addr, 10)
	SetBalance(addr, 0)
	if AccountStored(addr) || len(AllAccountsForTest()) != 0 || GetAccount(addr, 2).Address != addr {
		t.Fatal("empty account did not return to absence")
	}
	if err := SetAccountCommitments(addr, [common.AddressLength]byte{4}, [common.AddressLength]byte{5}, 2, true); err != nil {
		t.Fatal(err)
	}
	if !AccountStored(addr) || GetBalance(addr) != 0 {
		t.Fatal("zero-balance account lost its commitment")
	}
}
