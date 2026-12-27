package handlers

import (
	"fmt"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

// The validator count is of the accounts that may produce blocks, not of
// every account with stake (an attester was counted on the mainnet).
func TestValidatorCountLeavesOutAttesters(t *testing.T) {
	node, att := common.MinStakingForNode, common.MinStakingForAttester
	defer func() { common.MinStakingForNode, common.MinStakingForAttester = node, att }()
	common.MinStakingForNode, common.MinStakingForAttester = 100000000000000, 100000000000
	op, none := "00000000000000000000000000000000000000aa", "0000000000000000000000000000000000000000"
	r := ValidatorsResponse{Validators: []ValidatorInfo{
		{ID: 1, TotalStaked: 2001000, OperatorAddress: op}, {ID: 2, TotalStaked: 1000000, OperatorAddress: op},
		{ID: 3, TotalStaked: 5000000, OperatorAddress: none}, {ID: 4, TotalStaked: 2500, OperatorAddress: op},
		{ID: 5, TotalStaked: 999, OperatorAddress: op}}}
	setRoles(&r)
	for i, want := range []string{"validator", "validator", "", "attester", ""} {
		if r.Validators[i].Role != want {
			t.Errorf("account %d: role %q, want %q", i+1, r.Validators[i].Role, want)
		}
	}
	if r.ActiveValidators != 2 {
		t.Errorf("%d validators, want 2", r.ActiveValidators)
	}
	var many ValidatorsResponse
	for i := 1; i <= 200; i++ {
		many.Validators = append(many.Validators, ValidatorInfo{ID: i, TotalStaked: float64(1000000 + i), OperatorAddress: fmt.Sprintf("%040x", i)})
	}
	setRoles(&many)
	if many.ActiveValidators != account.MaxActiveStakingNodes || many.Validators[0].Role != "attester" || many.Validators[199].Role != "validator" {
		t.Errorf("%d validators of 200, smallest %q, largest %q", many.ActiveValidators, many.Validators[0].Role, many.Validators[199].Role)
	}
}
