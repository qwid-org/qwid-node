package account

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

func TestOnlyStakeChangeCutsDeposits(t *testing.T) {
	t.Cleanup(SnapshotStateForTest())
	ResetStakingForTest()
	addr := [20]byte{0x36}
	const n = 2
	const h = int64(100)
	if err := Stake(addr, n, common.MinStakingUser, h, 1000, false); err != nil {
		t.Fatal(err)
	}
	before := GetStakingEntry(n, addr)
	if len(before.Deposits) != 1 {
		t.Fatalf("missing deposit: %+v", before)
	}
	if err := RewardStakerTransitional(addr[:], 17, h+100, n); err != nil {
		t.Fatal(err)
	}
	after := GetStakingEntry(n, addr)
	if after.Rewards != 17 {
		t.Fatalf("rewards %d", after.Rewards)
	}
	after.Rewards = 0
	if !bytes.Equal(EncodeStakingEntry(before), EncodeStakingEntry(after)) {
		t.Fatal("reward credit changed entry fields other than rewards")
	}
	if err := Unstake(addr, n, -common.MinStakingUser, h+100, 2000); err != nil {
		t.Fatal(err)
	}
	e := GetStakingEntry(n, addr)
	if len(e.Deposits) != 0 || e.LastStakeHeight != h+100 || e.Rewards != 17 {
		t.Fatalf("after full exit: %+v", e)
	}
}
