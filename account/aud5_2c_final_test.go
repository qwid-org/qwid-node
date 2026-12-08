package account

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// Stage 2C final fix wave, M-2 (ruling: documented, not changed): only the
// still-LOCKED remainder of a third-party lock is foreign to the operator
// candidacy. What a third party's lock has released counts as the staker's
// own, and all of it once the lock is fully released - the staker could
// withdraw and re-stake it anyway, and must already be flagged operational.
func TestReleasedPartOfAThirdPartyLockCountsAsOwnStake(t *testing.T) {
	a, b, payer := lockAddr(0x71), lockAddr(0x72), lockAddr(0x73)
	acct := StakingAccountsType{AllStakingAccounts: map[[common.AddressLength]byte]legacyStakingAccount{
		a: {StakingAccount: StakingAccount{Address: a, StakedBalance: 5000, OperationalAccount: true, OperationalSince: 1}},
		// 1000 of b's own, 6000 locked by payer at height 10, 1000 a block.
		b: {StakingAccount: StakingAccount{Address: b, StakedBalance: 7000, OperationalAccount: true, OperationalSince: 1,
			LockedAmount: []int64{6000}, ReleasePerBlock: []int64{1000}, LockedInitBlock: []int64{10},
			LockSender: []common.Address{addrOf(payer)}, LockSlots: []byte{1}}},
	}}
	sb := acct.AllStakingAccounts[b]
	for _, c := range []struct {
		height, own int64
		candidate   [common.AddressLength]byte
	}{
		{10, 1000, a}, // all locked: only b's own 1000
		{12, 3000, a}, // 2000 released counts as b's own
		{15, 6000, b}, // 5000 released: b's own 6000 beats a's 5000
		{16, 7000, b}, // fully released: all of it is b's own
		{100, 7000, b},
	} {
		if got := sb.OwnStake(c.height); got != c.own {
			t.Errorf("OwnStake(%d) = %d, want %d", c.height, got, c.own)
		}
		if got, ok := operatorCandidateOf(&acct, c.height); !ok || got != c.candidate {
			t.Errorf("candidate at %d = %x, want %x", c.height, got[:1], c.candidate[:1])
		}
	}
}
