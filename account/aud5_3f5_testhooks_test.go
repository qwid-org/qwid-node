package account

import (
	"go/parser"
	"go/token"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

func addrN(b byte) (a [common.AddressLength]byte) {
	a[common.AddressLength-1] = b
	return
}

func TestHooksRoundTrip(t *testing.T) {
	ResetStateForTest()
	acc := Account{
		Address: addrN(1), Balance: 12345, TransactionDelay: 99, SentCount: 3, ReceivedCount: 4,
		RecoveryCommit: addrN(2), RecoveryPendingCommit: addrN(3), RecoveryPendingHeight: 7,
		SpareCommit: addrN(4), SparePendingCommit: addrN(5),
		MultiSignNumber: 2, MultiSignAddresses: [][common.AddressLength]byte{addrN(6), addrN(7)},
	}
	SetAccountForTest(acc)
	if got := GetAccount(addrN(1), 0); !reflect.DeepEqual(got, acc) {
		t.Fatalf("account: %+v != %+v", got, acc)
	}
	if got := GetAccount(addrN(9), 0); got.Address != addrN(9) || got.Balance != 0 {
		t.Fatalf("absent account: %+v", got)
	}

	e := StakingEntry{
		Staker: addrN(10), Stake: 5000, Rewards: 17, LastStakeHeight: 40, Operational: true, OperationalSince: 1234,
		Locks: []Lock{
			{Amount: 100, Release: 10, InitBlock: 5, Sender: addrN(11), Slots: 2},
			{Amount: 200, Release: 20, InitBlock: 6, Sender: addrN(10), Slots: 0},
		},
		Deposits: []HeightAmount{{Height: 30, Amount: 300}, {Height: 40, Amount: 400}},
	}
	SetStakingEntryForTest(3, e)
	if got := GetStakingEntry(3, addrN(10)); !reflect.DeepEqual(got, e) {
		t.Fatalf("entry: %+v != %+v", got, e)
	}
	if got := GetStakingEntry(3, addrN(99)); got.Staker != addrN(99) || got.Stake != 0 {
		t.Fatalf("absent entry: %+v", got)
	}

	SetDelegatedForTest(3, func(d *Delegated) {
		d.StakeChangedAt, d.Operator, d.PendingOperator, d.PendingSince = 77, addrN(20), addrN(21), 88
		d.RandCommit, d.RandCommitHeight = [32]byte{1, 2, 3}, 99
		d.Total, d.Stakers = 12345, 77 // derived: ignored
	})
	d := GetDelegated(3)
	if d.StakeChangedAt != 77 || d.Operator != addrN(20) || d.PendingOperator != addrN(21) || d.PendingSince != 88 ||
		d.RandCommit != ([32]byte{1, 2, 3}) || d.RandCommitHeight != 99 || d.Total != 5000 || d.Stakers != 1 {
		t.Fatalf("delegated: %+v", d)
	}

	bind := RecoveryBind{Identity: addrN(30), Payload: [32]byte{9}, Height: 5}
	SetRecoveryBindForTest([32]byte{1}, bind)
	if got, ok := GetRecoveryBind([32]byte{1}); !ok || got != bind {
		t.Fatalf("bind: %+v %v", got, ok)
	}

	SetPoolForTest(addrN(40), Pool{CoinPool: 1000, TokenPool: 2000})
	if got := GetPool(addrN(40)); got != (Pool{CoinPool: 1000, TokenPool: 2000}) {
		t.Fatalf("pool: %+v", got)
	}
	SetSharesForTest(addrN(40), addrN(41), 55)
	if SharesForTest(addrN(40), addrN(41)) != 55 {
		t.Fatal("shares")
	}
	SetDexProviderForTest(addrN(40), addrN(41), 6, 7)
	if c, k := DexProviderForTest(addrN(40), addrN(41)); c != 6 || k != 7 {
		t.Fatal("provider balances")
	}
	if got := GetPool(addrN(40)); got != (Pool{CoinPool: 1000, TokenPool: 2000}) {
		t.Fatalf("provider balances changed the pool: %+v", got)
	}
	if err := CheckInvariantsForTest(); err != nil {
		t.Fatal(err)
	}
	if got := AllAccountsForTest(); len(got) != 1 || got[0].Address != addrN(1) {
		t.Fatal("AllAccountsForTest")
	}
	if got := AllStakingEntriesForTest(3); len(got) != 1 || got[0].Staker != addrN(10) {
		t.Fatal("AllStakingEntriesForTest")
	}
	// A returned account does not alias the stored one.
	got := GetAccount(addrN(1), 0)
	got.MultiSignAddresses[0] = addrN(99)
	if GetAccount(addrN(1), 0).MultiSignAddresses[0] != addrN(6) {
		t.Fatal("GetAccount returned the live slice")
	}
}

func TestSnapshotStateForTestRestores(t *testing.T) {
	ResetStateForTest()
	SetAccountForTest(Account{Address: addrN(1), Balance: 5})
	SetStakingEntryForTest(2, StakingEntry{Staker: addrN(2), Stake: 9})
	restore := SnapshotStateForTest()
	SetAccountForTest(Account{Address: addrN(1), Balance: 6})
	SetStakingEntryForTest(2, StakingEntry{Staker: addrN(2), Stake: 10})
	restore()
	if GetAccount(addrN(1), 0).Balance != 5 || GetStakingEntry(2, addrN(2)).Stake != 9 {
		t.Fatal("state not restored")
	}
}

func TestStakingEntryMethodsEqualOld(t *testing.T) {
	r := rand.New(rand.NewSource(5))
	staker := addrN(1)
	for i := 0; i < 200; i++ {
		sa := StakingAccount{StakedBalance: r.Int63n(1 << 40), Address: staker}
		e := StakingEntry{Staker: staker, Stake: sa.StakedBalance}
		for j, nl := 0, r.Intn(5); j < nl; j++ {
			amt := r.Int63n(1<<30) + 1
			rel := r.Int63n(amt) + 1
			if r.Intn(10) == 0 {
				rel = 0
			}
			init := r.Int63n(1000)
			sender := staker
			if r.Intn(2) == 0 {
				sender = addrN(byte(2 + r.Intn(3)))
			}
			slots := byte(r.Intn(4))
			sa.LockedAmount = append(sa.LockedAmount, amt)
			sa.ReleasePerBlock = append(sa.ReleasePerBlock, rel)
			sa.LockedInitBlock = append(sa.LockedInitBlock, init)
			sa.LockSender = append(sa.LockSender, common.Address{ByteValue: sender})
			sa.LockSlots = append(sa.LockSlots, slots)
			e.Locks = append(e.Locks, Lock{Amount: amt, Release: rel, InitBlock: init, Sender: sender, Slots: slots})
		}
		for _, h := range []int64{0, 3, 500, 1000, 1 << 30} {
			for k := range sa.LockedAmount {
				if got, want := e.LockedRemainder(k, h), sa.LockedRemainder(k, h); got != want {
					t.Fatalf("LockedRemainder(%d,%d): %d != %d", k, h, got, want)
				}
			}
			if got, want := e.LockedTotal(h), sa.lockedTotal(h); got != want {
				t.Fatalf("LockedTotal(%d): %d != %d", h, got, want)
			}
			if got, want := e.OwnStake(h), sa.OwnStake(h); got != want {
				t.Fatalf("OwnStake(%d): %d != %d", h, got, want)
			}
		}
	}
}

func TestGetDelegatedAggregates(t *testing.T) {
	ResetStateForTest()
	SetStakingEntryForTest(5, StakingEntry{Staker: addrN(1), Stake: 100, Rewards: 3})
	SetStakingEntryForTest(5, StakingEntry{Staker: addrN(2), Stake: 250, Rewards: 4})
	SetStakingEntryForTest(5, StakingEntry{Staker: addrN(3), Stake: 0, Rewards: 5})
	SetStakingEntryForTest(6, StakingEntry{Staker: addrN(1), Stake: 7})
	SetAccountForTest(Account{Address: addrN(1), Balance: 11})
	SetAccountForTest(Account{Address: addrN(2), Balance: 22})
	d := GetDelegated(5)
	if d.Total != 350 || d.Stakers != 2 || len(d.Schedule) != 0 {
		t.Fatalf("delegated 5: %+v", d)
	}
	if d := GetDelegated(6); d.Total != 7 || d.Stakers != 1 {
		t.Fatalf("delegated 6: %+v", d)
	}
	if d := GetDelegated(7); d.Total != 0 || d.Stakers != 0 {
		t.Fatalf("delegated 7: %+v", d)
	}
	if got, want := Totals(), (SupplyTotals{Balances: 33, Staked: 357, Rewards: 12}); got != want {
		t.Fatalf("Totals %+v != %+v", got, want)
	}
	if err := CheckInvariantsForTest(); err != nil {
		t.Fatal(err)
	}
}

func TestResetStateForTestEmptiesEverything(t *testing.T) {
	SetAccountForTest(Account{Address: addrN(1), Balance: 5, PendingTransactionDelay: 100, PolicyPendingHeight: 3})
	SetStakingEntryForTest(2, StakingEntry{Staker: addrN(2), Stake: 9})
	SetDelegatedForTest(2, func(d *Delegated) { d.Operator = addrN(2) })
	SetRecoveryBindForTest([32]byte{1}, RecoveryBind{Height: 1})
	SetPoolForTest(addrN(3), Pool{CoinPool: 1, TokenPool: 1})
	SetSharesForTest(addrN(3), addrN(4), 1)
	stakingRWMutex.Lock()
	operatorTouched[2] = true
	stakingRWMutex.Unlock()
	gen := StakingGeneration()
	ResetStateForTest()
	if StakingGeneration() == gen {
		t.Fatal("generation not bumped")
	}
	if len(AllAccountsForTest()) != 0 || GetAccount(addrN(1), 0).Balance != 0 {
		t.Fatal("accounts")
	}
	if _, ok := GetRecoveryBind([32]byte{1}); ok {
		t.Fatal("bind")
	}
	for n := 0; n < 256; n++ {
		if len(AllStakingEntriesForTest(n)) != 0 || !reflect.DeepEqual(GetDelegated(n), Delegated{}) {
			t.Fatalf("staking %d", n)
		}
		if stakingState[n].AllStakingAccounts == nil {
			t.Fatalf("staking map %d not initialised", n)
		}
	}
	if GetPool(addrN(3)) != (Pool{}) || SharesForTest(addrN(3), addrN(4)) != 0 {
		t.Fatal("dex")
	}
	if operatorTouched[2] {
		t.Fatal("operator triggers")
	}
	if nativeAccounts.policyDue.Len() != 0 {
		t.Fatal("pending policy index")
	}
	if Totals() != (SupplyTotals{}) {
		t.Fatal("totals")
	}
}

// TestNoProductionCallsTestHooks: the hooks are for tests; no non-test file
// outside account/testhooks.go may reference one of its ForTest names.
func TestNoProductionCallsTestHooks(t *testing.T) {
	src, err := os.ReadFile("testhooks.go")
	if err != nil {
		t.Fatal(err)
	}
	f, err := parser.ParseFile(token.NewFileSet(), "testhooks.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for name, obj := range f.Scope.Objects {
		if strings.HasSuffix(name, "ForTest") && obj != nil {
			names = append(names, name)
		}
	}
	if len(names) < 12 {
		t.Fatalf("found only %d hook names: %v", len(names), names)
	}
	root := ".."
	err = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			switch info.Name() {
			case ".git", ".claude", ".superpowers", "node_modules":
				return filepath.SkipDir
			}
			return nil
		}
		slash := filepath.ToSlash(path)
		// internal/wiredchain is the test fixture package (it imports
		// testing, no binary links it): the one non-test caller.
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") ||
			slash == "../account/testhooks.go" || strings.HasPrefix(slash, "../internal/wiredchain/") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, n := range names {
			if strings.Contains(string(b), n) {
				t.Errorf("%s references the test hook %s", path, n)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
