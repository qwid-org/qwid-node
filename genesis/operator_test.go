package genesis

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

// Stage 2C: the genesis allocation's candidate operates each delegated
// account from height 0, nothing pending; an account with stake but no
// operational staker has none. The operator's self-locked genesis stake
// counts in full.
func TestGenesisOperatorIsTheAllocationsCandidate(t *testing.T) {
	saved := account.StakingAccounts
	t.Cleanup(func() { account.StakingAccounts = saved })
	for i := range account.StakingAccounts {
		account.StakingAccounts[i] = account.StakingAccountsType{AllStakingAccounts: map[[common.AddressLength]byte]account.StakingAccount{}}
	}
	min := common.MinStakingForNode
	op, delegator, lone := [common.AddressLength]byte{1}, [common.AddressLength]byte{2}, [common.AddressLength]byte{3}
	put := func(n int, addr [common.AddressLength]byte, s GenesisStaking) {
		account.StakingAccounts[n].AllStakingAccounts[addr] = genesisStakingAccount(s, addr, addr, 1000, nil)
	}
	put(1, op, GenesisStaking{Amount: min, OperationalAccount: true, LockedAmount: min, ReleasedPerBlock: account.MinLockRelease(min)})
	put(1, delegator, GenesisStaking{Amount: 5 * min})
	put(2, lone, GenesisStaking{Amount: 5 * min})
	initGenesisOperators()
	if got := account.StakingAccounts[1]; got.Operator != op || got.PendingSince != 0 {
		t.Fatalf("account 1: operator %x pending since %d, want %x from height 0", got.Operator, got.PendingSince, op)
	}
	if !account.IsTop128StakingNode(1, common.Address{ByteValue: op}, 1) {
		t.Fatal("the genesis operator does not operate block 1")
	}
	var none [common.AddressLength]byte
	if got := account.StakingAccounts[2]; got.Operator != none || got.PendingSince != 0 {
		t.Fatalf("account 2 without an operational staker: operator %x pending since %d", got.Operator, got.PendingSince)
	}
}
