package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

// Audit 2026-12-04 M9: the state root commits to every input of producer
// eligibility - StakeChangedAt (the tie-break of IsTop128StakingNode) and the
// positive deposits inside the maturity window (ProducerStakeMatured) - and to
// nothing that may legitimately differ between nodes.

const m9Parent int64 = 1000

func m9Setup(t *testing.T) {
	t.Helper()
	withBalanceTestDB(t)
	InitStateDB()
	t.Cleanup(account.SnapshotStateForTest())
	account.ResetStateForTest()
	a := testAddress(0x51)
	b := testAddress(0x52)
	account.SetDelegatedForTest(3, func(d *account.Delegated) { d.StakeChangedAt = 1_700_000_000 })
	account.SetStakingEntryForTest(3, account.StakingEntry{Staker: a.ByteValue, Stake: common.MinStakingForNode, Operational: true, Deposits: []account.HeightAmount{{Height: m9Parent - common.MinNumberOfBlocksInStake, Amount: 7}, {Height: m9Parent - common.MinNumberOfBlocksInStake + 1, Amount: 11}, {Height: m9Parent, Amount: 13}}})
	account.SetStakingEntryForTest(3, account.StakingEntry{Staker: b.ByteValue, Stake: 17, Deposits: []account.HeightAmount{{Height: m9Parent - 3, Amount: 17}}})
}

func m9Root(t *testing.T, parent int64) common.Hash {
	t.Helper()
	r, err := ComputeStateRoot()
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestStateRootCommitsStakeChangedAt(t *testing.T) {
	m9Setup(t)
	r0 := m9Root(t, m9Parent)
	account.SetDelegatedForTest(3, func(d *account.Delegated) { d.StakeChangedAt++ })
	if m9Root(t, m9Parent) == r0 {
		t.Fatal("StakeChangedAt (the stake tie-break) is not in the state root")
	}
}

func TestStateRootCommitsNondefaultDelegatedRecord(t *testing.T) {
	m9Setup(t)
	r0 := m9Root(t, m9Parent)
	account.SetDelegatedForTest(9, func(d *account.Delegated) { d.StakeChangedAt = 42 }) // no stakers: no eligibility input
	if m9Root(t, m9Parent) == r0 {
		t.Fatal("missing delegated record from the state root")
	}
}

func TestStateRootCommitsStoredDeposits(t *testing.T) {
	m9Setup(t)
	e := account.GetStakingEntry(3, testAddress(0x51).ByteValue)
	for i := range e.Deposits {
		before := m9Root(t, m9Parent)
		e.Deposits[i].Amount++
		account.SetStakingEntryForTest(3, e)
		if m9Root(t, m9Parent) == before {
			t.Fatalf("missing deposit at height %d", e.Deposits[i].Height)
		}
	}
}

func TestStateRootStakingIndependentOfInsertionOrder(t *testing.T) {
	m9Setup(t)
	want := m9Root(t, m9Parent)
	entries := account.AllStakingEntriesForTest(3)
	for _, e := range entries {
		account.SetStakingEntryForTest(3, account.StakingEntry{Staker: e.Staker})
	}
	for i := len(entries) - 1; i >= 0; i-- {
		account.SetStakingEntryForTest(3, entries[i])
	}
	if m9Root(t, m9Parent) != want {
		t.Fatal("staking root changed with insertion order")
	}
}
func TestStateRootProducerAndValidatorAgree(t *testing.T) {
	m9Setup(t)
	before := common.GetHeight()
	t.Cleanup(func() { common.SetHeight(before) })
	common.SetHeight(m9Parent)
	produced, err := ComputeStateRoot()
	if err != nil {
		t.Fatal(err)
	}
	common.SetHeight(m9Parent + common.MinNumberOfBlocksInStake)
	after, err := ComputeStateRoot()
	if err != nil || produced != after {
		t.Fatalf("unchanged staking state at another tip: %v", err)
	}
	block := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: m9Parent + 1, StateRoot: produced}}}
	if err := VerifyStateRoot(block); err != nil {
		t.Fatalf("validator refused the producer's root: %v", err)
	}
}
