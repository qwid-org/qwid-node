package genesis

import (
	"encoding/hex"
	"os"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// firstBlockVerdictOfGenesis is the producer verdict for block 1 on the state
// the node's own genesis creation leaves (InitGenesis's steps on a fresh
// registry), the reference the signing preflight must agree with.
func firstBlockVerdictOfGenesis(t *testing.T, g Genesis) error {
	t.Helper()
	defer account.TakeWriterForTest()()
	withTempRegistry(t)
	savedPool := transactionsPool.GlobalMerkleTree
	transactionsPool.InitPermanentTrie()
	t.Cleanup(func() { transactionsPool.GlobalMerkleTree = savedPool })
	restore := account.SnapshotStateForTest()
	defer restore()
	account.ResetStateForTest()
	bl := CreateBlockFromGenesis(g)
	hashes := make([][]byte, len(bl.TransactionsHashes))
	for i, h := range bl.TransactionsHashes {
		hashes[i] = h.GetBytes()
	}
	trie, err := transactionsPool.BuildMerkleTree(0, hashes, transactionsPool.GlobalMerkleTree.DB)
	if err != nil {
		t.Fatal(err)
	}
	defer trie.Destroy()
	if _, err := blocks.ProcessBlockTransfers(bl, bl, blocks.GenesisSettlement(account.GetReward(common.InitSupply)), trie); err != nil {
		t.Fatal(err)
	}
	blocks.ApplyGenesisOperatorChanges()
	return firstBlockProducerRefusal(account.LiveView(1))
}

// R4-CONSENSUS-05: genesisTool sign refuses a config under which no
// delegated account can produce block 1, naming why, and agrees with the
// state genesis creation leaves - including stake a genesis transaction
// locks in, which matures at once like the allocation.
func TestProducerRefusalAgreesWithGenesisCreation(t *testing.T) {
	logger.InitLogger()
	w := genesisTestWallet(t)
	first, second := hex.EncodeToString(w.Account1.PublicKey.GetBytes()), hex.EncodeToString(w.Account2.PublicKey.GetBytes())
	recipient := policyHot()
	cases := []struct {
		name string
		edit func(g *Genesis)
		want string // "" = a producer exists
	}{
		{"node minimum staked", func(g *Genesis) { g.StakedBalances[0].Amount = g.MinStakingForNode }, ""},
		{"below the node minimum", func(g *Genesis) {}, "min_staking_for_node"},
		{"no operational staker", func(g *Genesis) {
			g.StakedBalances[0].Amount, g.StakedBalances[0].OperationalAccount = g.MinStakingForNode, false
		}, "no operator"},
		{"node minimum reached by a genesis lock", func(g *Genesis) {
			tx := &g.Transactions[0]
			tx.Amount, tx.LockedAmount = g.MinStakingForNode, g.MinStakingForNode
			tx.ReleasedPerBlock = account.MinLockRelease(g.MinStakingForNode)
		}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := signableConfig(t, first, second, recipient)
			c.edit(&g)
			common.ClearChainTagForTest(t)
			if _, err := SignConfig(&g, w); err != nil {
				t.Fatalf("setup: %v", err)
			}
			got := func() error {
				defer account.TakeWriterForTest()()
				return ProducerRefusal(g)
			}()
			if c.want == "" && got != nil {
				t.Fatalf("a config with a producer for block 1 was refused: %v", got)
			}
			if c.want != "" && (got == nil || !strings.Contains(got.Error(), c.want)) {
				t.Fatalf("refusal %v, want one naming %q", got, c.want)
			}
			if ref := firstBlockVerdictOfGenesis(t, g); (ref == nil) != (got == nil) {
				t.Fatalf("the preflight says %v, genesis creation leaves %v", got, ref)
			}
		})
	}
}

// The unsigned fixture of the stage 3E genesis shape has its producer.
func TestProducerRefusalAcceptsThe3EFixture(t *testing.T) {
	logger.InitLogger()
	raw, err := os.ReadFile("testdata/genesis-3e.json")
	if err != nil {
		t.Fatal(err)
	}
	g, err := DecodeConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	defer account.TakeWriterForTest()()
	if err := ProducerRefusal(g); err != nil {
		t.Fatalf("the 3E fixture was refused: %v", err)
	}
}
