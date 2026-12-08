package account

import (
	"errors"
	"math/rand"
	"testing"
)

func TestAccountBalanceAPIKeepsMapBehaviour(t *testing.T) {
	t.Cleanup(SnapshotStateForTest())
	ResetStateForTest()
	r := rand.New(rand.NewSource(39))
	balances := map[[20]byte]int64{}
	for i := 0; i < 500; i++ {
		addr := [20]byte{byte(r.Intn(100))}
		_, stored := balances[addr]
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
		if got := GetAccount(addr, 0); got.Balance != want || got.Address != addr || !AccountStored(addr) {
			t.Fatalf("step %d: account %v, want balance %d", i, got, want)
		}
	}
}

func TestUpdateAccountErrorLeavesStateUnchanged(t *testing.T) {
	t.Cleanup(SnapshotStateForTest())
	ResetStateForTest()
	addr := [20]byte{8}
	stop := errors.New("stop")
	change := func(a *Account) error { a.Balance = 9; return stop }
	if err := UpdateAccount(addr, 2, change); err != stop || AccountStored(addr) {
		t.Fatal("failed update created an account")
	}
	a := Account{Address: addr, MultiSignAddresses: [][20]byte{{7}}, SentCount: 2, ReceivedCount: 3}
	SetAccountForTest(a)
	if err := UpdateAccount(addr, 2, func(a *Account) error { a.MultiSignAddresses[0][0] = 42; return stop }); err != stop {
		t.Fatal(err)
	}
	if got := GetAccount(addr, 2); got.MultiSignAddresses[0][0] != 7 {
		t.Fatal("failed edit leaked a signer")
	}
	if sent, received, events := HistoryCounters(addr); sent != 2 || received != 3 || events != 0 {
		t.Fatal("unexpected history counters")
	}
}
