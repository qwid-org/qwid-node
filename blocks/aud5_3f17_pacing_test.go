package blocks

import (
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"testing"
)

func TestExpirePacingRemovesEntryAtWindowEnd(t *testing.T) {
	defer account.TakeWriterForTest()()

	t.Cleanup(account.SnapshotStateForTest())
	account.ResetStateForTest()
	const h = int64(100)
	for i, wait := range []int64{0, 500} {
		addr := [common.AddressLength]byte{byte(i + 1)}
		account.SetStakingEntryForTest(1, account.StakingEntry{Staker: addr, Stake: common.MinStakingUser, Rewards: wait})
		if err := account.Unstake(addr, 1, -common.MinStakingUser, h, 1000); err != nil {
			t.Fatal(err)
		}
		due := h + common.MinNumberOfBlocksInStake
		account.ExpirePacing(due - 1)
		if account.GetStakingEntry(1, addr).LastStakeHeight != h {
			t.Fatal("pacing forgotten before window end")
		}
		if err := account.StakeChangeRefusal(addr, 1, common.MinStakingUser, due); err != nil {
			t.Fatal(err)
		}
		if wait > 0 {
			account.ExpirePacing(h + wait)
			if account.GetStakingEntry(1, addr).LastStakeHeight != h {
				t.Fatal("pacing forgotten while rewards remain")
			}
			if err := account.WithdrawReward(addr, 1, -wait, h+wait); err != nil {
				t.Fatal(err)
			}
			due = h + wait
		}
		account.ExpirePacing(due)
		if account.GetStakingEntry(1, addr).LastStakeHeight != 0 {
			t.Fatal("empty entry survived expiry")
		}
		dw, ew := account.StakingWritesForTest()
		account.ExpirePacing(due)
		account.CleanYoungLockIndex(due)
		account.RecordTouchedOperatorCandidates(due)
		account.PromoteDueOperators(due)
		account.RestartPendingOperatorChanges(due)
		if _, err := account.VoidLocks(3, due, 1000); err != nil {
			t.Fatal(err)
		}
		if d, e := account.StakingWritesForTest(); d != dw || e != ew {
			t.Fatal("idle maintenance wrote staking records")
		}
	}
}
