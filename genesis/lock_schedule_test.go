package genesis

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

// Stage 2C: a genesis lock breaking the schedule rule is refused at load,
// with a message naming the entry and the minimum release rate.
func TestGenesisRefusesLocksOutsideTheSchedule(t *testing.T) {
	ok := Genesis{
		StakedBalances: []GenesisStaking{{Account: "aa", Amount: 1e16, LockedAmount: 0, ReleasedPerBlock: 0},
			{Account: "bb", Amount: 1e16, LockedAmount: 1e15, ReleasedPerBlock: 1e8}},
		Transactions: []GenesisTransactions{{Account: "cc", Amount: 1e15, LockedAmount: 5e14, ReleasedPerBlock: 1e8}},
	}
	if err := validateGenesisLocks(ok); err != nil {
		t.Fatalf("a config within the schedule was refused: %v", err)
	}
	slow := ok
	slow.StakedBalances = append([]GenesisStaking{}, ok.StakedBalances...)
	slow.StakedBalances[1] = GenesisStaking{Account: "bb", Amount: 1e16, LockedAmount: 1e16, ReleasedPerBlock: 1e8}
	err := validateGenesisLocks(slow)
	if err == nil {
		t.Fatal("an allocation locking 1e16 at 1e8 per block (~31 years) was accepted")
	}
	for _, want := range []string{"staked_balances[1]", "bb", "634195840"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("message %q does not name %q", err, want)
		}
	}
	if err := applyGenesisParams(slow); err == nil {
		t.Fatal("applyGenesisParams accepted the config")
	}
	forever := ok
	forever.Transactions = []GenesisTransactions{{Account: "cc", Amount: 1e15, LockedAmount: 5e14, ReleasedPerBlock: 0}}
	if err := validateGenesisLocks(forever); err == nil || !strings.Contains(err.Error(), "transactions[0]") {
		t.Fatalf("a genesis transaction locking forever: %v", err)
	}
}

// A genesis lock belongs to the staker itself, mask 0, and counts as its
// own stake.
func TestGenesisStakingLockBelongsToTheStaker(t *testing.T) {
	defer account.TakeWriterForTest()()

	addr := [common.AddressLength]byte{0x71}
	t.Cleanup(account.SnapshotStateForTest())
	account.ResetStateForTest()
	amount := int64(1e15)
	if err := account.SetGenesisStake(addr, 1, amount, amount, account.MinLockRelease(amount), 1, false); err != nil {
		t.Fatal(err)
	}
	sa := account.GetStakingEntry(1, addr)
	if len(sa.Locks) != 1 || sa.Locks[0].Sender != addr || sa.Locks[0].Slots != 0 {
		t.Fatalf("genesis locks %+v", sa.Locks)
	}
	if got := sa.OwnStake(1); got != amount {
		t.Fatalf("OwnStake = %d, want %d", got, amount)
	}
}

// Task 11 fix round 1: a genesis lock never names the DEX pool account as
// its staker, in an allocation or a genesis transaction.
func TestGenesisLockRefusedForTheDexAccount(t *testing.T) {
	dexAddr := common.GetDexAccountAddress()
	dex := strings.ToLower(common.Bytes2Hex(dexAddr.ByteValue[:]))
	staking := Genesis{StakedBalances: []GenesisStaking{{Account: dex, Amount: 1e15, LockedAmount: 1e15, ReleasedPerBlock: 1e8}}}
	if err := validateGenesisLocks(staking); err == nil || !strings.Contains(err.Error(), "staked_balances[0]") {
		t.Fatalf("an allocation locking into the DEX account: %v", err)
	}
	tx := Genesis{Transactions: []GenesisTransactions{{Account: dex, Amount: 1e15, LockedAmount: 5e14, ReleasedPerBlock: 1e8}}}
	if err := validateGenesisLocks(tx); err == nil || !strings.Contains(err.Error(), "transactions[0]") {
		t.Fatalf("a genesis transaction locking for the DEX account: %v", err)
	}
	unlocked := Genesis{Transactions: []GenesisTransactions{{Account: dex, Amount: 1e15}}}
	if err := validateGenesisLocks(unlocked); err != nil {
		t.Fatalf("no lock, nothing to refuse here: %v", err)
	}
}
