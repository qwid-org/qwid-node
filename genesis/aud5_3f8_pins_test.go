package genesis

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/qwid-org/qwid-node/wallet"
)

func initPinnedGenesis(t *testing.T, w *wallet.Wallet) (Genesis, common.Address) {
	t.Helper()
	logger.InitLogger()
	withTempRegistry(t)
	transactionsPool.InitPermanentTrie()
	blocks.InitStateDB()
	t.Cleanup(account.SnapshotStateForTest())
	account.ResetStateForTest()
	raw, err := os.ReadFile(fixture3E)
	if err != nil {
		t.Fatal(err)
	}
	var g Genesis
	if err = json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	first, second := hex.EncodeToString(w.Account1.PublicKey.GetBytes()), hex.EncodeToString(w.Account2.PublicKey.GetBytes())
	addr := identityOfHex(t, first, second)
	g.OperatorPubKey, g.OperatorPubKey2 = first, second
	stake := &g.StakedBalances[0]
	stake.Account, stake.PubKey, stake.PubKey2 = addr.GetHex(), first, second
	common.ClearChainTagForTest(t)
	if _, err := SignConfig(&g, w); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".qwid", "genesis", "config")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	raw, err = json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "genesis.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	InitGenesis(true)
	return g, addr
}

func TestGenesisStateFieldsPinned(t *testing.T) {
	g, addr := initPinnedGenesis(t, genesisTestWallet(t))
	stake := &g.StakedBalances[0]
	bl, err := blocks.LoadBlock(0)
	if err != nil {
		t.Fatal(err)
	}
	d := account.GetDelegated(1)
	e := account.GetStakingEntry(1, addr.ByteValue)
	if e.Stake != stake.Amount || !e.Operational || e.OperationalSince != g.Timestamp || e.LastStakeHeight != 0 || e.LockedTotal(0) != 0 || d.Operator != addr.ByteValue || d.StakeChangedAt != g.Timestamp || d.PendingSince != 0 || d.PendingOperator != ([common.AddressLength]byte{}) {
		t.Fatalf("genesis staking: delegated %+v, entry %+v", d, e)
	}
	for id := 1; id <= 255; id++ {
		d := account.GetDelegated(id)
		for p := int64(0); p <= 40; p++ {
			if got := account.MaturedStakeInDelegatedAccount(id, p); got != d.Total {
				t.Fatalf("id %d parent %d: matured %d, total %d", id, p, got, d.Total)
			}
		}
	}
	if !blocks.ProducerStakeMatured(1, 1) {
		t.Fatal("genesis producer is immature at height one")
	}
	totals := account.Totals()
	if e.Rewards+d.Unsettled != account.GetReward(common.InitSupply) || totals.Balances+totals.Staked+totals.Rewards+bl.BlockFee != bl.GetBlockSupply() {
		t.Fatalf("genesis reward %d, totals %+v, fee %d, supply %d", e.Rewards, totals, bl.BlockFee, bl.GetBlockSupply())
	}
	recipient, err := genesisRecipient(g.Transactions[0])
	if err != nil {
		t.Fatal(err)
	}
	if a := account.GetAccount(recipient.ByteValue, 0); a.TransactionDelay != 720 || a.HasPendingPolicy() {
		t.Fatalf("genesis recipient policy %+v", a)
	}
}
