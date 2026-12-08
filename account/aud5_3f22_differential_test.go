package account_test

import (
	"crypto/sha256"
	"fmt"
	"math/rand"
	"os"
	"reflect"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
)

var _ account.KV = (*stateDB.NativeSpace)(nil)

type observedState struct {
	bytes                   [32]byte
	totals                  account.SupplyTotals
	total, mature, eligible int64
	operator                common.Address
	outcome                 string
}

func applyGeneratedChange(t *testing.T, r *rand.Rand, h int64) (int, string) {
	t.Helper()
	n := 1 + r.Intn(3)
	a := [20]byte{byte(1 + r.Intn(12))}
	b := [20]byte{byte(14 + r.Intn(3))}
	coin := [20]byte{90, byte(n)}
	key := [32]byte{a[0]}
	qty := int64(1 + r.Intn(100))
	var err error
	var result any
	switch r.Intn(22) {
	case 0:
		err = account.AddBalance(a, qty)
	case 1:
		account.SetBalance(a, qty)
	case 2:
		err = account.SetAccountCommitments(a, b, [20]byte{31}, h, false)
	case 3:
		err = account.SetPendingPolicy(a, 20, 0, nil, h)
	case 4:
		result = account.AddRecoveryBind(key, account.RecoveryBind{Identity: a, Payload: [32]byte{99}, Height: h})
	case 5:
		account.DeleteRecoveryBind(key)
	case 6:
		err = account.Stake(a, n, common.MinStakingUser, h, h, true)
	case 7:
		err = account.Unstake(a, n, -common.MinStakingUser, h, h)
	case 8:
		err = account.StakeLocked(a, n, common.MinStakingUser, qty, qty, h, h, false, 1)
	case 9:
		err = account.StakeLockedFor(a, b, n, common.MinStakingUser, qty, qty, h, h, 2)
	case 10:
		result, err = account.VoidLocks(2, h, h)
	case 11:
		err = account.DistributeReward(n, qty, h)
	case 12:
		err = account.CreditReward(n, a, qty, h)
	case 13:
		err = account.WithdrawReward(a, n, -qty, h)
	case 14:
		err = account.SetRandCommit(n, [32]byte{a[0]}, h)
	case 15:
		account.ClearRandCommit(n)
	case 16:
		p, z := account.PoolAndShares(coin, &a)
		if p.TotalShares == 0 {
			p = account.Pool{CoinPool: 1000, TokenPool: 1000, TotalShares: 1000}
		}
		p.CoinPool += qty
		p.TokenPool += qty
		p.TotalShares += qty
		account.SetLiquidity(coin, a, p, z+qty)
	case 17:
		p, z := account.PoolAndShares(coin, &a)
		if z > 0 {
			p.CoinPool--
			p.TokenPool--
			p.TotalShares--
			account.SetLiquidity(coin, a, p, z-1)
		}
	case 18:
		p := account.GetPool(coin)
		if p.TokenPool > 2 {
			p.CoinPool++
			p.TokenPool--
			account.SetPool(coin, p)
		}
	case 19:
		if h%5 == 0 {
			account.RecordSchemeBreak(h)
		}
	case 20:
		prev := account.GetBalance(a)
		account.SetBalance(a, prev+1)
		account.SetBalance(a, prev)
	case 21:
		acc := account.GetAccount(a, 0)
		acc.SentCount = qty
		acc.ReceivedCount = qty / 2
		account.SetAccountForTest(acc)
	}
	account.RecordTouchedOperatorCandidates(h)
	account.PromoteDueOperators(h)
	account.PromoteDuePolicies(h)
	account.ExpirePacing(h)
	account.CleanYoungLockIndex(h)
	account.PruneRecoveryBinds(h)
	return n, fmt.Sprint(result, err)
}

func TestStoreAndMapImplementationsAgree(t *testing.T) {
	t.Cleanup(account.SnapshotStateForTest())
	account.ResetStateForTest()
	count := 2000
	if os.Getenv("QWID_HEAVY_TESTS") == "1" {
		count = 10000
	}
	expected := make([]observedState, count)
	for pass := 0; pass < 2; pass++ {
		var kv account.KV
		if pass == 1 {
			store, err := stateDB.OpenStore(stateDB.NewMemBackend())
			if err != nil {
				t.Fatal(err)
			}
			kv = store.Native()
			defer account.UseStoreImplForTest(kv)()
		}
		r := rand.New(rand.NewSource(322))
		for i := range expected {
			h := int64(i + 1)
			n, outcome := applyGeneratedChange(t, r, h)
			view := account.LiveView(h + 1)
			got := observedState{totals: account.Totals(), total: view.Total(n), mature: view.Matured(n), eligible: view.EligibleStake(), operator: view.Operator(n), outcome: outcome}
			if pass == 0 {
				got.bytes = sha256.Sum256(account.NativeMapBytesForTest())
				expected[i] = got
				continue
			}
			got.bytes = sha256.Sum256(account.NativeStoreBytesForTest(kv))
			if got != expected[i] {
				t.Fatalf("height %d: store %+v, map %+v", h, got, expected[i])
			}
		}
	}
}

func TestStoredBytesAreFunctionOfOperations(t *testing.T) {
	type checkpoint struct {
		root common.Hash
		dump map[string][]byte
	}
	var checkpoints []checkpoint
	for pass := 0; pass < 2; pass++ {
		func() {
			backend := stateDB.NewMemBackend()
			store, err := stateDB.OpenStore(backend)
			if err != nil {
				t.Fatal(err)
			}
			defer account.UseStoreImplForTest(store.Native())()
			r := rand.New(rand.NewSource(3220))
			for h := int64(1); h <= 300; h++ {
				n, _ := applyGeneratedChange(t, r, h)
				if pass == 1 {
					addr := [20]byte{byte(h%12 + 1)}
					bal := account.GetBalance(addr)
					account.SetBalance(addr, bal+1)
					account.SetBalance(addr, bal)
					account.GetAccount(addr, h+999)
					account.GetAccount(addr, h-1)
					token := [20]byte{90, byte(n)}
					account.SetPool(token, account.GetPool(token))
					account.SetShares(token, addr, account.GetShares(token, addr))
					account.LiveView(h + 1)
				}
				if h%10 != 0 {
					continue
				}
				root, err := store.NativeRoot()
				if err != nil {
					t.Fatal(err)
				}
				if err := store.Persist(h, nil, nil); err != nil {
					t.Fatal(err)
				}
				got := checkpoint{root, backend.Dump(common.NativeValueDBPrefix)}
				if pass == 0 {
					checkpoints = append(checkpoints, got)
				} else if !reflect.DeepEqual(got, checkpoints[h/10-1]) {
					t.Fatalf("height %d durable records or root differ after read/no-op operations", h)
				}
			}
		}()
	}
}
