package genesis

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// R4-STATE-01: a staking position holds at most common.MaxActiveLocks genesis
// locks, counted over staked_balances and transactions alike, per (staker,
// delegated id). Load refuses the one past the cap - genesis creation would
// stop on it (account.StakeLocked's "active stake lock limit on position").
func TestGenesisLocksPerPositionBounded(t *testing.T) {
	const staker = "abababababababababababababababababababab"
	lock := func(id int16) GenesisTransactions {
		return GenesisTransactions{Account: staker, Amount: 1e12, LockedAmount: 1e12, ReleasedPerBlock: 1e8, DelegatedAccount: id}
	}
	g := Genesis{StakedBalances: []GenesisStaking{{Account: staker, DelegatedAccount: 1, Amount: 1e15, LockedAmount: 1e15, ReleasedPerBlock: 1e8}}}
	for i := 1; i < int(common.MaxActiveLocks); i++ {
		g.Transactions = append(g.Transactions, lock(1))
	}
	// Another delegated id and another staker are other positions.
	g.Transactions = append(g.Transactions, lock(2), GenesisTransactions{Account: strings.Repeat("02", 20), Amount: 1e12, LockedAmount: 1e12, ReleasedPerBlock: 1e8, DelegatedAccount: 1})
	if err := validateGenesisLocks(g); err != nil {
		t.Fatalf("%d locks in one position were refused: %v", common.MaxActiveLocks, err)
	}
	over := g
	over.Transactions = append(append([]GenesisTransactions{}, g.Transactions...), lock(1))
	err := validateGenesisLocks(over)
	last := fmt.Sprintf("transactions[%d]", len(over.Transactions)-1)
	if err == nil || !strings.Contains(err.Error(), last) || !strings.Contains(err.Error(), fmt.Sprintf("more than %d genesis locks", common.MaxActiveLocks)) {
		t.Fatalf("lock %d of one position: %v, want a refusal naming %s", common.MaxActiveLocks+1, err, last)
	}
	if err := applyGenesisParams(over); err == nil {
		t.Fatal("applyGenesisParams accepted the config")
	}
	// The same hex in upper case names the same position.
	upper := g
	upper.Transactions = append(append([]GenesisTransactions{}, g.Transactions...), lock(1))
	upper.Transactions[len(upper.Transactions)-1].Account = strings.ToUpper(staker)
	if validateGenesisLocks(upper) == nil {
		t.Fatal("an upper-case spelling of the staker escaped the count")
	}
}

// The fixture of the next genesis and the shipped config load under the cap,
// unedited.
func TestGenesisConfigsWithinLockCap(t *testing.T) {
	for _, path := range []string{fixture3E, "config/genesis.json"} {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var g Genesis
		if err := json.Unmarshal(b, &g); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if err := validateGenesisLocks(g); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}
}
