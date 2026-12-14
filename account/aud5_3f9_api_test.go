package account

import (
	"errors"
	"math/rand"
	"reflect"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

func TestAccountBalanceAPIKeepsMapBehaviour(t *testing.T) {
	defer TakeWriterForTest()()

	t.Cleanup(SnapshotStateForTest())
	ResetStateForTest()
	r := rand.New(rand.NewSource(39))
	balances := map[[common.AddressLength]byte]int64{}
	for i := 0; i < 500; i++ {
		addr := [common.AddressLength]byte{byte(r.Intn(100))}
		stored := balances[addr] != 0
		if AccountStored(addr) != stored || SenderKnown(addr, 0) != stored || SenderKnown(addr, 7) != stored {
			t.Fatalf("step %d: unexpected sender existence", i)
		}
		delta := r.Int63n(101) - 50
		balance := balances[addr]
		want := balance + delta
		err := AddBalance(addr, delta)
		if (err != nil) != (want < 0) {
			t.Fatalf("step %d: balance %d, delta %d, error %v", i, balance, delta, err)
		}
		if want < 0 {
			want = balance
		}
		balances[addr] = want
		if got := GetAccount(addr, 0); got.Balance != want || got.Address != addr || AccountStored(addr) != (want != 0) {
			t.Fatalf("step %d: account %v, want balance %d", i, got, want)
		}
	}
}

func TestUpdateAccountErrorLeavesStateUnchanged(t *testing.T) {
	defer TakeWriterForTest()()

	t.Cleanup(SnapshotStateForTest())
	ResetStateForTest()
	addr := [common.AddressLength]byte{8}
	stop := errors.New("stop")
	change := func(a *Account) error { a.Balance = 9; return stop }
	if err := UpdateAccount(addr, 2, change); err != stop || AccountStored(addr) {
		t.Fatal("failed update created an account")
	}
	a := Account{Address: addr, MultiSignAddresses: [][common.AddressLength]byte{{7}}, SentCount: 2, ReceivedCount: 3}
	SetAccountForTest(a)
	if err := UpdateAccount(addr, 2, func(a *Account) error {
		defer TakeWriterForTest()()
		a.MultiSignAddresses[0][0] = 42
		return stop
	}); err != stop {
		t.Fatal(err)
	}
	if got := GetAccount(addr, 2); got.MultiSignAddresses[0][0] != 7 {
		t.Fatal("failed edit leaked a signer")
	}
	if sent, received, events := HistoryCounters(addr); sent != 2 || received != 3 || events != 0 {
		t.Fatal("unexpected history counters")
	}
}

func TestStakingPagesAndPositions(t *testing.T) {
	t.Cleanup(SnapshotStateForTest())
	ResetStateForTest()
	for _, v := range []byte{5, 1, 7, 3} {
		SetStakingEntryForTest(7, StakingEntry{Staker: [common.AddressLength]byte{v}, Stake: int64(v)})
	}
	a := ScanStakers(7, [common.AddressLength]byte{}, 2)
	if len(a) != 2 || a[0].Stake != 1 || a[1].Stake != 3 {
		t.Fatalf("first page %+v", a)
	}
	b := ScanStakers(7, a[1].Staker, 8)
	if len(b) != 2 || b[0].Stake != 5 || b[1].Stake != 7 {
		t.Fatalf("second page %+v", b)
	}
	SetStakingEntryForTest(2, StakingEntry{Staker: a[0].Staker, Rewards: 1})
	pos := StakingOf(a[0].Staker)
	if len(pos) != 2 || pos[0].ID != 2 || pos[0].Entry.Rewards != 1 || pos[1].ID != 7 || pos[1].Entry.Stake != 1 {
		t.Fatalf("positions %+v", pos)
	}
}

func TestStakingOfLockedAtNextHeight(t *testing.T) {
	t.Cleanup(SnapshotStateForTest())
	ResetStateForTest()
	tip := common.GetHeight()
	t.Cleanup(func() { common.SetHeight(tip) })
	common.SetHeight(12)
	staker := [common.AddressLength]byte{4}
	SetStakingEntryForTest(7, StakingEntry{Staker: staker, Stake: 30, Locks: []Lock{{Amount: 30, Release: 5, InitBlock: 10, Sender: staker}}})
	positions := StakingOf(staker)
	if len(positions) != 1 || positions[0].Locked != 15 {
		t.Fatalf("at tip 12, want 15 locked at height 13, got %+v", positions)
	}
}

func TestAPIWrappersEqualOldFunctions(t *testing.T) {
	t.Cleanup(SnapshotStateForTest())
	type observation struct {
		err       string
		accounts  []Account
		entries   []StakingEntry
		delegated Delegated
	}
	run := func(reference bool) []observation {
		defer TakeWriterForTest()()

		ResetStateForTest()
		r := rand.New(rand.NewSource(903))
		out := make([]observation, 500)
		for i := range out {
			owner := [common.AddressLength]byte{byte(1 + r.Intn(7))}
			sender := [common.AddressLength]byte{byte(11 + r.Intn(7))}
			amount := int64(r.Intn(1000) + 1)
			height := int64(40 + i)
			blockTime := 10 * height
			kind := r.Intn(3)
			operational := kind != 2 && r.Intn(2) == 0
			locked, release := int64(0), int64(0)
			payer := owner
			mask := byte(0)
			if kind != 0 {
				locked = amount
				release = amount
				mask = byte(1 + r.Intn(3))
			}
			if kind == 2 {
				payer = sender
			}
			var err error
			switch {
			case reference:
				err = stake(owner[:], amount, height, blockTime, 1, operational, locked, release, kind == 2, payer, mask)
			case kind == 0:
				err = Stake(owner, 1, amount, height, blockTime, operational)
			case kind == 1:
				err = StakeLocked(owner, 1, amount, locked, release, height, blockTime, operational, mask)
			default:
				err = StakeLockedFor(owner, sender, 1, amount, locked, release, height, blockTime, mask)
			}
			if err != nil {
				out[i].err = err.Error()
			}
			out[i].accounts = AllAccountsForTest()
			out[i].entries = AllStakingEntriesForTest(1)
			out[i].delegated = GetDelegated(1)
		}
		return out
	}
	want, got := run(true), run(false)
	for i := range want {
		if !reflect.DeepEqual(got[i], want[i]) {
			t.Fatalf("step %d differs from legacy stake", i)
		}
	}
}
