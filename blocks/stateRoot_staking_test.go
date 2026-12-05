package blocks

import (
	"bytes"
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
	saved := account.StakingAccounts
	t.Cleanup(func() { account.StakingAccounts = saved })
	account.Accounts = account.AccountsType{AllAccounts: map[[common.AddressLength]byte]account.Account{}}
	account.StakingAccounts = [256]account.StakingAccountsType{}
	for id := range account.StakingAccounts {
		account.StakingAccounts[id].AllStakingAccounts = map[[common.AddressLength]byte]account.StakingAccount{}
	}
	a := testAddress(0x51)
	b := testAddress(0x52)
	account.StakingAccounts[3].StakeChangedAt = 1_700_000_000
	account.StakingAccounts[3].AllStakingAccounts[a.ByteValue] = account.StakingAccount{
		Address:            a.ByteValue,
		StakedBalance:      common.MinStakingForNode,
		OperationalAccount: true,
		StakingDetails: map[int64][]account.StakingDetail{
			0:                                            {{Amount: 5, Reward: 1, LastUpdated: 1}},
			m9Parent - common.MinNumberOfBlocksInStake:     {{Amount: 7, LastUpdated: 2}}, // just outside
			m9Parent - common.MinNumberOfBlocksInStake + 1: {{Amount: 11, LastUpdated: 3}},
			m9Parent: {{Amount: 13, LastUpdated: 4}, {Amount: -2, LastUpdated: 4}, {Reward: 9, LastUpdated: 4}},
		},
	}
	account.StakingAccounts[3].AllStakingAccounts[b.ByteValue] = account.StakingAccount{
		Address:       b.ByteValue,
		StakedBalance: 17,
		StakingDetails: map[int64][]account.StakingDetail{
			m9Parent - 3: {{Amount: 17, LastUpdated: 5}},
		},
	}
}

func m9Root(t *testing.T, parent int64) common.Hash {
	t.Helper()
	r, err := ComputeStateRoot(parent)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func m9Detail(id int, marker byte, h int64, f func(d []account.StakingDetail) []account.StakingDetail) {
	addr := testAddress(marker).ByteValue
	sa := account.StakingAccounts[id].AllStakingAccounts[addr]
	sa.StakingDetails[h] = f(sa.StakingDetails[h])
	account.StakingAccounts[id].AllStakingAccounts[addr] = sa
}

func TestStateRootCommitsStakeChangedAt(t *testing.T) {
	m9Setup(t)
	r0 := m9Root(t, m9Parent)
	account.StakingAccounts[3].StakeChangedAt++
	if m9Root(t, m9Parent) == r0 {
		t.Fatal("StakeChangedAt (the stake tie-break) is not in the state root")
	}
}

func TestStateRootIgnoresStakeChangedAtOfEmptyID(t *testing.T) {
	m9Setup(t)
	r0 := m9Root(t, m9Parent)
	account.StakingAccounts[9].StakeChangedAt = 42 // no stakers: no eligibility input
	if m9Root(t, m9Parent) != r0 {
		t.Fatal("StakeChangedAt of an empty delegated account changed the state root")
	}
}

func TestStateRootCommitsDepositsInsideMaturityWindow(t *testing.T) {
	for _, h := range []int64{m9Parent - common.MinNumberOfBlocksInStake + 1, m9Parent} {
		m9Setup(t)
		r0 := m9Root(t, m9Parent)
		m9Detail(3, 0x51, h, func(d []account.StakingDetail) []account.StakingDetail {
			d[0].Amount++
			return d
		})
		if m9Root(t, m9Parent) == r0 {
			t.Fatalf("a deposit at height %d inside the maturity window is not in the state root", h)
		}
	}
	// A new deposit at a height that had none.
	m9Setup(t)
	r0 := m9Root(t, m9Parent)
	m9Detail(3, 0x52, m9Parent-1, func(d []account.StakingDetail) []account.StakingDetail {
		return append(d, account.StakingDetail{Amount: 1})
	})
	if m9Root(t, m9Parent) == r0 {
		t.Fatal("a new deposit inside the maturity window is not in the state root")
	}
	// The same deposit moved to another height inside the window.
	m9Setup(t)
	r0 = m9Root(t, m9Parent)
	addr := testAddress(0x52).ByteValue
	sa := account.StakingAccounts[3].AllStakingAccounts[addr]
	sa.StakingDetails[m9Parent-4] = sa.StakingDetails[m9Parent-3]
	delete(sa.StakingDetails, m9Parent-3)
	account.StakingAccounts[3].AllStakingAccounts[addr] = sa
	if m9Root(t, m9Parent) == r0 {
		t.Fatal("moving a deposit within the maturity window did not change the state root")
	}
}

func TestStateRootIgnoresNonEligibilityDetails(t *testing.T) {
	cases := map[string]func(){
		"deposit just outside the window": func() {
			m9Detail(3, 0x51, m9Parent-common.MinNumberOfBlocksInStake, func(d []account.StakingDetail) []account.StakingDetail {
				d[0].Amount++
				return d
			})
		},
		"deposit above the parent height": func() {
			m9Detail(3, 0x51, m9Parent+1, func(d []account.StakingDetail) []account.StakingDetail {
				return append(d, account.StakingDetail{Amount: 99})
			})
		},
		"folded aggregate at key 0": func() {
			m9Detail(3, 0x51, 0, func(d []account.StakingDetail) []account.StakingDetail {
				d[0].Amount++
				d[0].Reward++
				return d
			})
		},
		"LastUpdated": func() {
			m9Detail(3, 0x51, m9Parent, func(d []account.StakingDetail) []account.StakingDetail {
				for i := range d {
					d[i].LastUpdated += 1000
				}
				return d
			})
		},
		"reward entry inside the window": func() {
			m9Detail(3, 0x51, m9Parent, func(d []account.StakingDetail) []account.StakingDetail {
				return append(d, account.StakingDetail{Reward: 5})
			})
		},
		"withdrawal inside the window": func() {
			m9Detail(3, 0x51, m9Parent, func(d []account.StakingDetail) []account.StakingDetail {
				return append(d, account.StakingDetail{Amount: -5})
			})
		},
	}
	for name, mutate := range cases {
		m9Setup(t)
		r0 := m9Root(t, m9Parent)
		mutate()
		if m9Root(t, m9Parent) != r0 {
			t.Fatalf("%s changed the state root", name)
		}
	}
}

// Rebuilding the staking maps in a different insertion order, many times,
// never changes the root.
func TestStateRootStakingIndependentOfMapOrder(t *testing.T) {
	m9Setup(t)
	want := m9Root(t, m9Parent)
	for i := 0; i < 200; i++ {
		for id := range account.StakingAccounts {
			old := account.StakingAccounts[id].AllStakingAccounts
			fresh := make(map[[common.AddressLength]byte]account.StakingAccount, len(old))
			for k, sa := range old {
				details := make(map[int64][]account.StakingDetail, len(sa.StakingDetails))
				for h, d := range sa.StakingDetails {
					details[h] = d
				}
				sa.StakingDetails = details
				fresh[k] = sa
			}
			account.StakingAccounts[id].AllStakingAccounts = fresh
		}
		if got := m9Root(t, m9Parent); got != want {
			t.Fatalf("iteration %d: the state root depends on map order", i)
		}
	}
}

// The producer stamps ComputeStateRoot(lastBlock height) on its block; the
// validator recomputes it in VerifyStateRoot from the block's own height. The
// deposits sit at both ends of the window, so an off-by-one on either side
// would make them disagree.
func TestStateRootProducerAndValidatorAgree(t *testing.T) {
	m9Setup(t)
	parent := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: m9Parent}}}
	produced := m9Root(t, parent.GetHeader().Height)
	block := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: m9Parent + 1, StateRoot: produced}}}
	if err := VerifyStateRoot(block); err != nil {
		t.Fatalf("validator refused the producer's root: %v", err)
	}
	if bytes.Equal(m9Root(t, m9Parent+1).GetBytes(), produced.GetBytes()) ||
		bytes.Equal(m9Root(t, m9Parent-1).GetBytes(), produced.GetBytes()) {
		t.Fatal("the window does not depend on the parent height (test cannot detect an off-by-one)")
	}
}

// The window never reaches folded data: pruneStakingDetails folds only keys
// older than StakingDetailsRetentionBlocks below the folding operation's
// height, which is at most the parent height.
func TestMaturityWindowInsideStakingDetailsRetention(t *testing.T) {
	if common.StakingDetailsRetentionBlocks <= common.MinNumberOfBlocksInStake {
		t.Fatalf("StakingDetailsRetentionBlocks %d must exceed MinNumberOfBlocksInStake %d",
			common.StakingDetailsRetentionBlocks, common.MinNumberOfBlocksInStake)
	}
}
