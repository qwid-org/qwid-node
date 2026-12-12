package blocks_test

import (
	"errors"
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

// R2-SALE-07: the producer's price (services.CreateBlockFromNonceMessage:
// oracles.PriceFromData on the parent view's eligible stake, the parent's
// price on any error; a bare block embeds no proofs, so it always carries
// the parent's) is the only price block application accepts
// (VerifyPriceOracle, in VerifyStakeDependent), under both rule sets. The
// precheck - CheckBaseBlock, which the fork gate runs on a competing block -
// does not judge the price: it accepts every candidate here, and application
// decides. Two validators, delegated accounts 1 (Op) and 2, submit
// different prices.
func TestPriceRuleProducerEqualsValidator(t *testing.T) {
	const low, high = int64(10_000_000), int64(20_000_000)
	for _, rules := range []string{"", common.ConsensusRulesV2} {
		for _, c := range []struct {
			name   string
			extra  int64 // account 2's stake above account 1's
			proofs bool
			want   string
		}{
			{"exact half", 0, true, "parent"},
			{"one base unit more at the high price", 1, true, "high"},
			{"bare block", 0, false, "parent"},
		} {
			t.Run("rules="+rules+"/"+c.name, func(t *testing.T) {
				saved := common.ConsensusRules
				common.ConsensusRules = rules
				t.Cleanup(func() { common.ConsensusRules = saved })
				ch, parent, v2 := twoValidatorChain(t, c.extra)
				h := parent.GetHeader().Height + 1

				bl := ch.Seal(t, parent)
				if c.proofs {
					p1, p2 := viewTestNonce(t, ch.Op, 1, parent, low), viewTestNonce(t, v2, 2, parent, high)
					bl.BaseBlock.OracleProofs = [][]byte{p1.GetBytes(), p2.GetBytes()}
					data, err := blocks.OracleDataFromProofs(bl.BaseBlock.OracleProofs)
					if err != nil {
						t.Fatal(err)
					}
					bl.BaseBlock.PriceOracleData = data
				}
				// The producer's rule.
				produced, err := oracles.PriceFromData(bl.BaseBlock.PriceOracleData, account.GetStakedInEligibleDelegatedAccounts(h))
				if err != nil {
					if !errors.Is(err, oracles.ErrPriceNotEstablished) {
						t.Fatalf("producer: %v", err)
					}
					produced = parent.BaseBlock.PriceOracle
				}
				want := map[string]int64{"parent": parent.BaseBlock.PriceOracle, "high": high}[c.want]
				if produced != want {
					t.Fatalf("the producer's price is %d, want %d (%s)", produced, want, c.want)
				}

				defer account.TakeWriterForTest()()
				root, err := blocks.ComputeStateRoot()
				if err != nil {
					t.Fatal(err)
				}
				try := func(price int64) error {
					b := bl
					b.BaseBlock.PriceOracle = price
					ch.Reseal(t, &b)
					tree, err := blocks.CheckBaseBlock(b, parent, true)
					if err != nil {
						t.Fatalf("precheck (CheckBaseBlock, the fork gate's) refused price %d: %v", price, err)
					}
					defer tree.Destroy()
					return blocks.CheckBlockAndTransferFunds(&b, parent, tree, true)
				}
				for _, p := range []int64{low, high, parent.BaseBlock.PriceOracle, (low + high) / 2} {
					if p == produced {
						continue
					}
					if err := try(p); err == nil || !strings.Contains(err.Error(), "price oracle check fails") {
						t.Errorf("application of price %d (the producer's %d): %v, want the price check", p, produced, err)
					}
					if now, err := blocks.ComputeStateRoot(); err != nil || now != root {
						t.Fatalf("a refused price changed the state: %v", err)
					}
				}
				if err := try(produced); err != nil {
					t.Fatalf("application refused the producer's price %d: %v", produced, err)
				}
			})
		}
	}
}

// twoValidatorChain is a wired chain whose delegated account 2 is operated by
// a second validator staking the node minimum plus extra (moved from the
// existing balances, so the supply stays what it was); Op holds the node
// minimum in account 1.
func twoValidatorChain(t *testing.T, extra int64) (*wiredchain.Chain, blocks.Block, *wiredchain.Key) {
	t.Helper()
	logger.InitLogger()
	db := &database.BlockchainDB{}
	pdb, err := db.InitPermanent(filepath.Join(t.TempDir(), "blockchain"))
	if err != nil {
		t.Skipf("RocksDB unavailable: %v", err)
	}
	saved, savedHeight := database.MainDB, common.GetHeight()
	database.MainDB = pdb
	t.Cleanup(func() {
		pdb.Close()
		database.MainDB = saved
		common.SetHeight(savedHeight)
		blocks.InitStateDB()
	})
	c := wiredchain.New(t)
	parent := c.Tip
	v2 := wiredchain.NewKey(t)
	op := account.GetAccount(c.Op.Addr.ByteValue, 0)
	op.Balance -= common.MinStakingForNode
	account.SetAccountForTest(op)
	x := account.GetAccount(c.X.Addr.ByteValue, 0)
	x.Balance -= extra
	account.SetAccountForTest(x)
	account.WithWriterForTest(func() {
		defer account.TakeWriterForTest()()
		if err := account.Stake(v2.Addr.ByteValue, 2, common.MinStakingForNode+extra, 40, 2, true); err != nil {
			t.Fatal(err)
		}
		account.RecordTouchedOperatorCandidates(40)
		account.ResetOperatorTriggers()
	})
	if !account.IsTop128StakingNode(2, v2.Addr, parent.GetHeader().Height+1) {
		t.Fatal("setup: the second validator is not eligible")
	}
	return c, parent, v2
}
