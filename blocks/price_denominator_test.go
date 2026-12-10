package blocks_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/oracles"
)

// R2-SALE-07 (price review Low-1): through real block application the
// majority is measured against the ELIGIBLE stake T - not the embedded stake
// E, nor all staked coins S. Validators: Op (account 1, the node minimum m,
// price low), v2 (account 2, m+1, price high) and v3 (account 3, s3, eligible);
// v4 stakes s4 in account 4 without intending to operate it, so the account
// has no operator and its stake is in S but not in T.
//   - v3's proof not embedded: E = 2m+1 > 2T/3, v2 alone holds more than half
//     of E but not of T - measured against E the price would be high, against
//     T it is not established and the parent's is carried.
//   - v3's proof embedded at high: E = T and high holds m+1+s3 > T/2, but
//     s4 > s3+1 keeps it at or below S/2 - measured against S the parent's
//     price would be carried.
func TestPriceMajorityMeasuredAgainstEligibleStake(t *testing.T) {
	const low, high = int64(10_000_000), int64(20_000_000)
	const s3, s4 = int64(200_000_000_000), int64(300_000_000_000)
	for _, rules := range []string{"", common.ConsensusRulesV2} {
		for _, c := range []struct {
			name       string
			v3Embedded bool
			want       string
		}{
			{"v3 not embedded", false, "parent"},
			{"v3 embedded at the high price", true, "high"},
		} {
			t.Run("rules="+rules+"/"+c.name, func(t *testing.T) {
				saved := common.ConsensusRules
				common.ConsensusRules = rules
				t.Cleanup(func() { common.ConsensusRules = saved })
				logger.InitLogger()
				db := &database.BlockchainDB{}
				pdb, err := db.InitPermanent(filepath.Join(t.TempDir(), "blockchain"))
				if err != nil {
					t.Skipf("RocksDB unavailable: %v", err)
				}
				savedDB, savedHeight := database.MainDB, common.GetHeight()
				database.MainDB = pdb
				t.Cleanup(func() {
					pdb.Close()
					database.MainDB = savedDB
					common.SetHeight(savedHeight)
					blocks.InitStateDB()
				})
				ch := wiredchain.New(t)
				parent := ch.Tip
				m := common.MinStakingForNode
				savedMin := common.MinStakingForNode
				common.MinStakingForNode = 100_000_000_000 // so v3's s3 is eligible
				t.Cleanup(func() { common.MinStakingForNode = savedMin })

				// The stakes move existing balances, so the supply stays.
				v2, v3, v4 := wiredchain.NewKey(t), wiredchain.NewKey(t), wiredchain.NewKey(t)
				op := account.GetAccount(ch.Op.Addr.ByteValue, 0)
				op.Balance -= m
				account.SetAccountForTest(op)
				x := account.GetAccount(ch.X.Addr.ByteValue, 0)
				x.Balance -= 1 + s3 + s4
				account.SetAccountForTest(x)
				account.WithWriterForTest(func() {
					defer account.TakeWriterForTest()()
					if err := account.Stake(v2.Addr.ByteValue, 2, m+1, 40, 2, true); err != nil {
						t.Fatal(err)
					}
					if err := account.Stake(v3.Addr.ByteValue, 3, s3, 40, 3, true); err != nil {
						t.Fatal(err)
					}
					if err := account.Stake(v4.Addr.ByteValue, 4, s4, 40, 4, false); err != nil {
						t.Fatal(err)
					}
					account.RecordTouchedOperatorCandidates(40)
					account.ResetOperatorTriggers()
				})
				h := parent.GetHeader().Height + 1
				for id, k := range map[int]*wiredchain.Key{1: ch.Op, 2: v2, 3: v3} {
					if !account.IsTop128StakingNode(id, k.Addr, h) {
						t.Fatalf("setup: validator %d is not eligible", id)
					}
				}
				if account.IsEligibleDelegatedAccount(4, h) {
					t.Fatal("setup: account 4 is eligible")
				}
				T := account.GetStakedInEligibleDelegatedAccounts(h)
				if T != m+m+1+s3 {
					t.Fatalf("setup: T = %d", T)
				}
				S := account.GetStakedInAllDelegatedAccounts()
				if S != T+s4 {
					t.Fatalf("setup: all staked = %d, want T + s4 = %d", S, T+s4)
				}

				bl := ch.Seal(t, parent)
				p1, p2, p3 := viewTestNonce(t, ch.Op, 1, parent, low), viewTestNonce(t, v2, 2, parent, high), viewTestNonce(t, v3, 3, parent, high)
				proofs := [][]byte{p1.GetBytes(), p2.GetBytes()}
				if c.v3Embedded {
					proofs = append(proofs, p3.GetBytes())
				}
				bl.BaseBlock.OracleProofs = proofs
				data, err := blocks.OracleDataFromProofs(proofs)
				if err != nil {
					t.Fatal(err)
				}
				bl.BaseBlock.PriceOracleData = data
				_, _, E, err := oracles.ParsePriceData(data)
				if err != nil {
					t.Fatal(err)
				}
				// Each case separates T from one wrong denominator.
				price := func(total int64) int64 {
					p, err := oracles.PriceFromData(data, total)
					if err != nil {
						return parent.BaseBlock.PriceOracle
					}
					return p
				}
				want := map[string]int64{"parent": parent.BaseBlock.PriceOracle, "high": high}[c.want]
				if got := price(T); got != want {
					t.Fatalf("setup: the price against T is %d, want %d", got, want)
				}
				if c.v3Embedded {
					if price(S) == want {
						t.Fatal("setup: all staked coins give the same price as T")
					}
				} else if price(E) == want {
					t.Fatal("setup: the embedded stake gives the same price as T")
				}

				defer account.TakeWriterForTest()()
				try := func(price int64) error {
					b := bl
					b.BaseBlock.PriceOracle = price
					ch.Reseal(t, &b)
					tree, err := blocks.CheckBaseBlock(b, parent, true)
					if err != nil {
						t.Fatalf("precheck refused price %d: %v", price, err)
					}
					defer tree.Destroy()
					return blocks.CheckBlockAndTransferFunds(&b, parent, tree, true)
				}
				other := map[string]int64{"parent": high, "high": parent.BaseBlock.PriceOracle}[c.want]
				if err := try(other); err == nil || !strings.Contains(err.Error(), "price oracle check fails") {
					t.Fatalf("price %d was not refused by the price check: %v", other, err)
				}
				if err := try(want); err != nil {
					t.Fatalf("price %d (measured against T) was refused: %v", want, err)
				}
			})
		}
	}
}
