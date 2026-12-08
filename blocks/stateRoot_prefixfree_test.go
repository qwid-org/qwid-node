package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

// Moving a position between delegated ids changes the staking commitment,
// even when both delegated records have the same total and staker count.
func TestStateRootStakingLayoutsDoNotCollide(t *testing.T) {
	m9Setup(t)
	first := account.StakingEntry{Staker: [common.AddressLength]byte{1}, Stake: 9}
	second := account.StakingEntry{Staker: [common.AddressLength]byte{2}, Stake: 9}
	account.SetStakingEntryForTest(1, first)
	account.SetStakingEntryForTest(20, second)
	before := m9Root(t, m9Parent)
	account.SetStakingEntryForTest(1, account.StakingEntry{Staker: first.Staker})
	account.SetStakingEntryForTest(20, account.StakingEntry{Staker: second.Staker})
	account.SetStakingEntryForTest(1, second)
	account.SetStakingEntryForTest(20, first)
	if before == m9Root(t, m9Parent) {
		t.Fatal("two different staking layouts hash to the same state root")
	}
}
