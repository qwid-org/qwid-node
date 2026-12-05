package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

// AUD-FINAL M1: the state-root encoding is prefix-free - every variable-length
// list carries its count - so two different states can never hash the same
// byte stream.

func leInt(b []byte) int64 {
	var v uint64
	for i := 7; i >= 0; i-- {
		v = v<<8 | uint64(b[i])
	}
	return int64(v)
}

// Without a staker count per delegated account, the stream of
//
//	A: id 1 {S1, S2}
//	B: id 1 {S1}, id 20 {S3}
//
// is identical when S2's address starts with id 20's StakeChangedAt and the
// length prefix of S3's address, and S2's following fields absorb S3's.
func TestStateRootStakingLayoutsDoNotCollide(t *testing.T) {
	m9Setup(t)
	account.StakingAccounts[3] = account.StakingAccountsType{AllStakingAccounts: map[[common.AddressLength]byte]account.StakingAccount{}}
	const changedAt = int64(5)
	var addr3 [common.AddressLength]byte
	for i := range addr3 {
		addr3[i] = byte(0xA0 + i)
	}
	var s1, s2 [common.AddressLength]byte
	s1[0] = 1
	copy(s2[0:8], common.GetByteInt64(changedAt))
	copy(s2[8:16], common.GetByteInt64(int64(common.AddressLength)))
	copy(s2[16:20], addr3[0:4])
	const s3Rewards = int64(77)
	staker1 := account.StakingAccount{Address: s1, StakedBalance: 9}
	staker3 := account.StakingAccount{Address: addr3, StakedBalance: 2, StakingRewards: s3Rewards, LastStakeHeight: 4}
	staker2 := account.StakingAccount{
		Address:         s2,
		StakedBalance:   leInt(addr3[4:12]),
		StakingRewards:  leInt(addr3[12:20]),
		LockedAmount:    []int64{s3Rewards, 0}, // count 2 = S3.StakedBalance
		LastStakeHeight: 4,
	}

	account.StakingAccounts[1].StakeChangedAt = 7
	account.StakingAccounts[1].AllStakingAccounts[s1] = staker1
	account.StakingAccounts[1].AllStakingAccounts[s2] = staker2
	rootA := m9Root(t, m9Parent)

	delete(account.StakingAccounts[1].AllStakingAccounts, s2)
	account.StakingAccounts[20].StakeChangedAt = changedAt
	account.StakingAccounts[20].AllStakingAccounts[addr3] = staker3
	rootB := m9Root(t, m9Parent)

	if rootA == rootB {
		t.Fatal("two different staking layouts hash to the same state root")
	}
}
