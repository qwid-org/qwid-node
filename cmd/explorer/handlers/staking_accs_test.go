package handlers

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

func accsEntry(t *testing.T, id int16, staked, rewards, locked int64) []byte {
	t.Helper()
	return account.EncodePosition(account.StakingPosition{ID: int(id), Locked: locked, Entry: account.StakingEntry{Stake: staked, Rewards: rewards}})
}

// The account page used to ask the node about delegated accounts 1-4 only,
// so a stake (an attester's above all) in account 5..255 never showed. ACCS
// answers for all of them at once.
func TestStakingFromACCSCoversHighDelegatedAccounts(t *testing.T) {
	reply := common.GetByteInt32(2)
	reply = append(reply, accsEntry(t, 2, 5e8, 1e8, 0)...)
	reply = append(reply, accsEntry(t, 200, 10e8, 3e8, 2e8)...)

	stake, rewards, locks, details, err := stakingFromACCS(reply)
	if err != nil {
		t.Fatal(err)
	}
	if stake != 15 || rewards != 4 || locks != 2 {
		t.Fatalf("totals stake=%v rewards=%v locks=%v, want 15 4 2", stake, rewards, locks)
	}
	if len(details) != 2 {
		t.Fatalf("want 2 staking details, got %d", len(details))
	}
	da200 := common.GetDelegatedAccountAddress(200)
	if details[1].DelegatedAccount != 200 || details[1].DelegatedAddress != da200.Text() || details[1].DelegatedAddressHex != da200.GetHex() {
		t.Fatalf("second detail is %s, want delegated account 200", details[1].DelegatedAddress)
	}
}

func TestStakingFromACCSToleratesBadReply(t *testing.T) {
	for _, reply := range [][]byte{nil, []byte("Timeout"), {0, 0, 0, 5, 1}} {
		stake, rewards, locks, details, err := stakingFromACCS(reply)
		if err == nil {
			t.Fatal("invalid reply accepted")
		}
		if stake != 0 || rewards != 0 || locks != 0 || len(details) != 0 {
			t.Fatalf("reply %q: want nothing, got %v %v %v %v", reply, stake, rewards, locks, details)
		}
	}
}
