package genesis

import (
	"strings"
	"testing"
)

func TestGenesisRejectsDuplicateStakePositionBeforeApplyingParameters(t *testing.T) {
	addr := strings.Repeat("ab", 20)
	g := Genesis{StakedBalances: []GenesisStaking{
		{Account: addr, DelegatedAccount: 3, Amount: 7},
		{Account: strings.ToUpper(addr), DelegatedAccount: 3, Amount: 11},
	}}
	if err := applyGenesisParams(g); err == nil || !strings.Contains(err.Error(), "duplicates staked_balances[0]") {
		t.Fatalf("duplicate stake position: %v", err)
	}
	g.StakedBalances[1].DelegatedAccount = 4
	if err := validateGenesisStakePositions(g); err != nil {
		t.Fatalf("distinct delegated accounts: %v", err)
	}
	g.StakedBalances[1] = GenesisStaking{Account: strings.Repeat("cd", 20), DelegatedAccount: 3}
	if err := validateGenesisStakePositions(g); err != nil {
		t.Fatalf("distinct stakers: %v", err)
	}
}
