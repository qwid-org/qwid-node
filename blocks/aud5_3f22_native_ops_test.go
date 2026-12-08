package blocks

import (
	"math/rand"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
)

func TestNativeOpsMatchReference(t *testing.T) {
	b := stateDB.NewMemBackend()
	s, err := stateDB.OpenStore(b)
	if err != nil {
		t.Fatal(err)
	}
	kv := s.Native()
	defer account.UseStoreImplForTest(kv)()
	check := func() {
		t.Helper()
		pairs := map[common.Hash]common.Hash{}
		for typ := range account.NativeTypeNames() {
			keys, values, err := kv.Scan(typ, nil, nil, 10000)
			if err != nil {
				t.Fatal(err)
			}
			for i, k := range keys {
				pairs[stateDB.NativePath(typ, k)] = stateDB.NativeLeafValue(typ, values[i])
			}
		}
		got, err := s.NativeRoot()
		want := stateDB.ReferenceRoot(stateDB.NativeTreeTags, pairs)
		if err != nil || got != want {
			t.Fatalf("root %x, want %x: %v", got, want, err)
		}
	}
	r := rand.New(rand.NewSource(3222))
	height := int64(0)
	for i := 1; i <= 10000; i++ {
		a := [20]byte{byte(1 + r.Intn(32))}
		n := 1 + r.Intn(8)
		z := int64(r.Intn(1000))
		switch r.Intn(6) {
		case 0:
			account.SetBalance(a, z)
		case 1:
			account.SetStakingEntryForTest(n, account.StakingEntry{Staker: a, Stake: z})
		case 2:
			if err := account.SetRandCommit(n, [32]byte{a[0]}, int64(i)); err != nil {
				t.Fatal(err)
			}
		case 3:
			account.SetPool(a, account.Pool{CoinPool: z, TokenPool: z, TotalShares: z})
		case 4:
			account.SetShares([20]byte{byte(n)}, a, z)
		case 5:
			if err := account.CreditReward(n, a, z, int64(i)); err != nil {
				t.Fatal(err)
			}
		}
		if r.Intn(197) == 0 {
			check()
		}
		if i%500 != 0 {
			continue
		}
		if i%1500 == 0 {
			if err := s.Discard(); err != nil {
				t.Fatal(err)
			}
			account.ReloadMirrors()
		} else if i%2000 == 0 && height >= 2 {
			if _, _, _, err := s.PrepareRewind(height - 2); err != nil {
				t.Fatal(err)
			}
			if err := s.CommitRewind(height-2, nil); err != nil {
				t.Fatal(err)
			}
			height--
			account.ReloadMirrors()
		} else {
			if err := s.Persist(height, nil, nil); err != nil {
				t.Fatal(err)
			}
			height++
		}
		check()
	}
}
