package account

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/stretchr/testify/assert"
)

func initTestStakingAccounts() {
	ResetStateForTest()
}

func TestStakingAccountMarshalUnmarshal(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()

	t.Run("marshal and unmarshal basic staking account", func(t *testing.T) {
		addr := [common.AddressLength]byte{}
		copy(addr[:], []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20})

		original := legacyStakingAccount{StakingAccount: StakingAccount{
			StakedBalance:      1000000,
			StakingRewards:     50000,
			LockedAmount:       []int64{},
			ReleasePerBlock:    []int64{},
			LockedInitBlock:    []int64{},
			DelegatedAccount:   addr,
			Address:            addr,
			OperationalAccount: true},
			StakingDetails: make(map[int64][]StakingDetail),
		}

		data := original.Marshal()
		assert.NotEmpty(t, data)

		var restored legacyStakingAccount
		err := restored.Unmarshal(data)
		assert.NoError(t, err)
		assert.Equal(t, original.StakedBalance, restored.StakedBalance)
		assert.Equal(t, original.StakingRewards, restored.StakingRewards)
		assert.Equal(t, original.OperationalAccount, restored.OperationalAccount)
	})

	t.Run("marshal and unmarshal with locked amounts", func(t *testing.T) {
		addr := [common.AddressLength]byte{}
		copy(addr[:], []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20})

		original := legacyStakingAccount{StakingAccount: StakingAccount{
			StakedBalance:      2000000,
			StakingRewards:     100000,
			LockedAmount:       []int64{500000, 300000},
			ReleasePerBlock:    []int64{1000, 500},
			LockedInitBlock:    []int64{100, 200},
			DelegatedAccount:   addr,
			Address:            addr,
			OperationalAccount: false},
			StakingDetails: make(map[int64][]StakingDetail),
		}

		data := original.Marshal()
		var restored legacyStakingAccount
		err := restored.Unmarshal(data)
		assert.NoError(t, err)
		assert.Equal(t, len(original.LockedAmount), len(restored.LockedAmount))
		assert.Equal(t, original.LockedAmount[0], restored.LockedAmount[0])
	})

	t.Run("marshal and unmarshal with staking details", func(t *testing.T) {
		addr := [common.AddressLength]byte{}
		original := legacyStakingAccount{StakingAccount: StakingAccount{
			StakedBalance:      1000000,
			StakingRewards:     0,
			LockedAmount:       []int64{},
			ReleasePerBlock:    []int64{},
			LockedInitBlock:    []int64{},
			DelegatedAccount:   addr,
			Address:            addr,
			OperationalAccount: true},
			StakingDetails: map[int64][]StakingDetail{
				100: {
					{Amount: 500000, Reward: 0, LastUpdated: 1234567890},
					{Amount: 500000, Reward: 1000, LastUpdated: 1234567900},
				},
			},
		}

		data := original.Marshal()
		var restored legacyStakingAccount
		err := restored.Unmarshal(data)
		assert.NoError(t, err)
		assert.Equal(t, len(original.StakingDetails), len(restored.StakingDetails))
	})

	t.Run("unmarshal with insufficient data", func(t *testing.T) {
		var sa legacyStakingAccount
		err := sa.Unmarshal([]byte{1, 2, 3})
		assert.Error(t, err)
	})
}

func TestStake(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	initTestStakingAccounts()

	t.Run("stake with valid params", func(t *testing.T) {
		defer TakeWriterForTest()()

		addr := common.RightPadBytes([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20}, common.AddressLength)
		err := Stake([common.AddressLength]byte(addr), 1, 1000000, 100, 100, true)
		assert.NoError(t, err)

		sa := getStakingAccountByAddressBytes(addr, 1)
		assert.Equal(t, int64(1000000), sa.StakedBalance)
		assert.True(t, sa.OperationalAccount)
	})

	t.Run("stake with locked amount", func(t *testing.T) {
		defer TakeWriterForTest()()

		addr := common.RightPadBytes([]byte{2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21}, common.AddressLength)
		err := StakeLocked([common.AddressLength]byte(addr), 2, 1000000, 500000, 1000, 100, 100, false, 1)
		assert.NoError(t, err)

		sa := getStakingAccountByAddressBytes(addr, 2)
		assert.Equal(t, int64(1000000), sa.StakedBalance)
		assert.Equal(t, 1, len(sa.LockedAmount))
		assert.Equal(t, int64(500000), sa.LockedAmount[0])
	})

	t.Run("stake with negative amount fails", func(t *testing.T) {
		defer TakeWriterForTest()()

		addr := common.RightPadBytes([]byte{3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22}, common.AddressLength)
		err := Stake([common.AddressLength]byte(addr), 1, -100, 100, 100, false)
		assert.Error(t, err)
	})

	t.Run("stake with locked amount greater than amount fails", func(t *testing.T) {
		defer TakeWriterForTest()()

		addr := common.RightPadBytes([]byte{4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23}, common.AddressLength)
		err := StakeLocked([common.AddressLength]byte(addr), 1, 1000, 2000, 100, 100, 100, false, 1)
		assert.Error(t, err)
	})

	t.Run("stake with release greater than locked fails", func(t *testing.T) {
		defer TakeWriterForTest()()

		addr := common.RightPadBytes([]byte{5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24}, common.AddressLength)
		err := StakeLocked([common.AddressLength]byte(addr), 1, 1000, 500, 600, 100, 100, false, 1)
		assert.Error(t, err)
	})

	t.Run("stake with wrong address length fails", func(t *testing.T) {
		addr := []byte{1, 2, 3} // Too short
		err := stake(addr, 1000, 100, 100, 1, false, 0, 0, false, [common.AddressLength]byte{}, 0)
		assert.Error(t, err)
	})
}

func TestStakeChangesCutExpiredDeposits(t *testing.T) {
	defer TakeWriterForTest()()

	logger.InitLogger()
	defer logger.CloseLogger()
	initTestStakingAccounts()

	addr := common.RightPadBytes([]byte{40, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19}, common.AddressLength)
	// Stake at three heights spaced beyond MinNumberOfBlocksInStake apart.
	h1 := int64(100)
	h2 := h1 + common.MinNumberOfBlocksInStake + 1
	h3 := h2 + common.MinNumberOfBlocksInStake + 1
	assert.NoError(t, Stake([common.AddressLength]byte(addr), 20, 1000, h1, h1, true))
	assert.NoError(t, Stake([common.AddressLength]byte(addr), 20, 1000, h2, h2, true))
	assert.NoError(t, Stake([common.AddressLength]byte(addr), 20, 1000, h3, h3, true))

	e := GetStakingEntry(20, [common.AddressLength]byte(addr))
	assert.Equal(t, int64(3000), e.Stake)
	assert.Equal(t, []HeightAmount{{Height: h3, Amount: 1000}}, e.Deposits)
}

// TestUnstakeLockedRemovalIndices verifies AC-H1: when several locked entries
// fully release at once, exactly those entries are removed and the remaining
// parallel slices stay aligned.
func TestUnstakeLockedRemovalIndices(t *testing.T) {
	defer TakeWriterForTest()()

	logger.InitLogger()
	defer logger.CloseLogger()
	initTestStakingAccounts()

	addr := [common.AddressLength]byte{41, 1, 2, 3}
	// Three locked entries: two release quickly, one large/slow entry survives.
	SetStakingEntryForTest(21, StakingEntry{
		Staker: addr,
		Stake:  1000,
		Locks: []Lock{
			{Amount: 10, Release: 10, InitBlock: 0, Sender: addr},
			{Amount: 10, Release: 10, InitBlock: 0, Sender: addr},
			{Amount: 900, Release: 1, InitBlock: 0, Sender: addr},
		},
	})

	// At height 5, entries 0 and 1 have fully released (10 - 5*10 <= 0); entry 2
	// still locks 900 - 5*1 = 895.
	err := Unstake(addr, 21, -10, common.MinNumberOfBlocksInStake+5, common.MinNumberOfBlocksInStake+5)
	assert.NoError(t, err)

	res := getStakingAccountByAddressBytes(addr[:], 21)
	assert.Equal(t, 1, len(res.LockedAmount), "only the surviving entry remains")
	assert.Equal(t, int64(900), res.LockedAmount[0])
	assert.Equal(t, int64(1), res.ReleasePerBlock[0])
	assert.Equal(t, len(res.LockedAmount), len(res.ReleasePerBlock))
	assert.Equal(t, len(res.LockedAmount), len(res.LockedInitBlock))
}

func TestUnstake(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	initTestStakingAccounts()

	t.Run("unstake with valid params", func(t *testing.T) {
		defer TakeWriterForTest()()

		addr := common.RightPadBytes([]byte{10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29}, common.AddressLength)
		// First stake
		err := Stake([common.AddressLength]byte(addr), 5, 1000000, 100, 100, true)
		assert.NoError(t, err)

		// Then unstake (negative amount)
		err = Unstake([common.AddressLength]byte(addr), 5, -500000, 150, 150)
		assert.NoError(t, err)

		sa := getStakingAccountByAddressBytes(addr, 5)
		assert.Equal(t, int64(500000), sa.StakedBalance)
	})

	t.Run("unstake with positive amount fails", func(t *testing.T) {
		defer TakeWriterForTest()()

		addr := common.RightPadBytes([]byte{11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30}, common.AddressLength)
		_ = Stake([common.AddressLength]byte(addr), 6, 1000000, 100, 100, true)

		err := Unstake([common.AddressLength]byte(addr), 6, 500000, 150, 150)
		assert.Error(t, err)
	})

	t.Run("unstake more than balance fails", func(t *testing.T) {
		defer TakeWriterForTest()()

		addr := common.RightPadBytes([]byte{12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31}, common.AddressLength)
		_ = Stake([common.AddressLength]byte(addr), 7, 1000000, 100, 100, true)

		err := Unstake([common.AddressLength]byte(addr), 7, -2000000, 150, 150)
		assert.Error(t, err)
	})

	t.Run("unstake clears operational status when balance is zero", func(t *testing.T) {
		defer TakeWriterForTest()()

		addr := common.RightPadBytes([]byte{13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32}, common.AddressLength)
		_ = Stake([common.AddressLength]byte(addr), 8, 1000000, 100, 100, true)

		err := Unstake([common.AddressLength]byte(addr), 8, -1000000, 150, 150)
		assert.NoError(t, err)

		sa := getStakingAccountByAddressBytes(addr, 8)
		assert.False(t, sa.OperationalAccount)
	})
}

func TestReward(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	initTestStakingAccounts()

	t.Run("reward with valid params", func(t *testing.T) {
		defer TakeWriterForTest()()

		addr := common.RightPadBytes([]byte{20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 36, 37, 38, 39}, common.AddressLength)
		_ = Stake([common.AddressLength]byte(addr), 10, 1000000, 100, 100, true)

		err := CreditReward(10, [common.AddressLength]byte(addr), 50000, 150)
		assert.NoError(t, err)

		sa := getStakingAccountByAddressBytes(addr, 10)
		assert.Equal(t, int64(50000), sa.StakingRewards)
	})

	t.Run("reward with negative amount fails", func(t *testing.T) {
		defer TakeWriterForTest()()

		addr := common.RightPadBytes([]byte{21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 36, 37, 38, 39, 40}, common.AddressLength)
		_ = Stake([common.AddressLength]byte(addr), 11, 1000000, 100, 100, true)

		err := CreditReward(11, [common.AddressLength]byte(addr), -1000, 150)
		assert.Error(t, err)
	})
}

func TestWithdrawReward(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	initTestStakingAccounts()

	t.Run("withdraw with valid params", func(t *testing.T) {
		defer TakeWriterForTest()()

		addr := common.RightPadBytes([]byte{30, 31, 32, 33, 34, 35, 36, 37, 38, 39, 40, 41, 42, 43, 44, 45, 46, 47, 48, 49}, common.AddressLength)
		_ = Stake([common.AddressLength]byte(addr), 15, 1000000, 100, 100, true)
		_ = CreditReward(15, [common.AddressLength]byte(addr), 100000, 150)

		err := WithdrawReward([common.AddressLength]byte(addr), 15, -50000, 200)
		assert.NoError(t, err)

		sa := getStakingAccountByAddressBytes(addr, 15)
		assert.Equal(t, int64(50000), sa.StakingRewards)
	})

	t.Run("withdraw with positive amount fails", func(t *testing.T) {
		defer TakeWriterForTest()()

		addr := common.RightPadBytes([]byte{31, 32, 33, 34, 35, 36, 37, 38, 39, 40, 41, 42, 43, 44, 45, 46, 47, 48, 49, 50}, common.AddressLength)
		_ = Stake([common.AddressLength]byte(addr), 16, 1000000, 100, 100, true)
		_ = CreditReward(16, [common.AddressLength]byte(addr), 100000, 150)

		err := WithdrawReward([common.AddressLength]byte(addr), 16, 50000, 200)
		assert.Error(t, err)
	})

	t.Run("withdraw more than rewards fails", func(t *testing.T) {
		defer TakeWriterForTest()()

		addr := common.RightPadBytes([]byte{32, 33, 34, 35, 36, 37, 38, 39, 40, 41, 42, 43, 44, 45, 46, 47, 48, 49, 50, 51}, common.AddressLength)
		_ = Stake([common.AddressLength]byte(addr), 17, 1000000, 100, 100, true)
		_ = CreditReward(17, [common.AddressLength]byte(addr), 50000, 150)

		err := WithdrawReward([common.AddressLength]byte(addr), 17, -100000, 200)
		assert.Error(t, err)
	})
}

func TestGetLockedAmount(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	initTestStakingAccounts()

	t.Run("no locked amount", func(t *testing.T) {
		defer TakeWriterForTest()()

		addr := common.RightPadBytes([]byte{40, 41, 42, 43, 44, 45, 46, 47, 48, 49, 50, 51, 52, 53, 54, 55, 56, 57, 58, 59}, common.AddressLength)
		_ = Stake([common.AddressLength]byte(addr), 20, 1000000, 100, 100, true)

		locked, err := GetLockedAmount(addr, 150, 20)
		assert.NoError(t, err)
		assert.Equal(t, int64(0), locked)
	})

	t.Run("with locked amount before release", func(t *testing.T) {
		defer TakeWriterForTest()()

		addr := common.RightPadBytes([]byte{41, 42, 43, 44, 45, 46, 47, 48, 49, 50, 51, 52, 53, 54, 55, 56, 57, 58, 59, 60}, common.AddressLength)
		_ = StakeLocked([common.AddressLength]byte(addr), 21, 1000000, 500000, 1000, 100, 100, true, 1)

		locked, err := GetLockedAmount(addr, 110, 21)
		assert.NoError(t, err)
		// After 10 blocks: 500000 - 10*1000 = 490000
		assert.Equal(t, int64(490000), locked)
	})

	t.Run("wrong address length", func(t *testing.T) {
		addr := []byte{1, 2, 3}
		_, err := GetLockedAmount(addr, 100, 1)
		assert.Error(t, err)
	})
}

func TestGetStakedInDelegatedAccount(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	initTestStakingAccounts()

	t.Run("empty delegated account", func(t *testing.T) {
		accs, sum, opAcc := getStakedInDelegatedAccount(50, 101)
		assert.Empty(t, accs)
		assert.Equal(t, int64(0), sum)
		assert.Equal(t, int64(0), opAcc.Balance)
	})

	t.Run("with staked accounts", func(t *testing.T) {
		defer TakeWriterForTest()()

		addr1 := common.RightPadBytes([]byte{50, 51, 52, 53, 54, 55, 56, 57, 58, 59, 60, 61, 62, 63, 64, 65, 66, 67, 68, 69}, common.AddressLength)
		addr2 := common.RightPadBytes([]byte{51, 52, 53, 54, 55, 56, 57, 58, 59, 60, 61, 62, 63, 64, 65, 66, 67, 68, 69, 70}, common.AddressLength)

		_ = Stake([common.AddressLength]byte(addr1), 51, 1000000, 100, 100, true)
		RecordTouchedOperatorCandidates(100)
		_ = Stake([common.AddressLength]byte(addr2), 51, 2000000, 100, 100, false)
		RecordTouchedOperatorCandidates(100)
		accs, sum, opAcc := getStakedInDelegatedAccount(51, 101)
		assert.Equal(t, 2, len(accs))
		assert.Equal(t, int64(3000000), sum)
		assert.Equal(t, int64(1000000), opAcc.Balance) // Operational account has 1000000
	})
}

func TestIsTop128StakingNode(t *testing.T) {
	defer TakeWriterForTest()()

	logger.InitLogger()
	defer logger.CloseLogger()
	initTestStakingAccounts()

	operator := func(id byte) common.Address {
		var address common.Address
		address.ByteValue[0] = id
		return address
	}

	// Fill 129 eligible delegated accounts with equal stakes. Earlier signed
	// timestamps win; the last one must therefore be outside the top 128.
	for id := 1; id <= 129; id++ {
		address := operator(byte(id))
		assert.NoError(t, Stake(address.ByteValue, id, common.MinStakingForNode, 100, int64(1000+id), true))
	}
	RecordTouchedOperatorCandidates(100)
	assert.True(t, IsTop128StakingNode(128, operator(128), 101))
	assert.False(t, IsTop128StakingNode(129, operator(129), 101))

	// Moving account 129's current stake timestamp earlier puts it ahead of
	// account 128. This directly exercises the "first wins" tie rule.
	SetDelegatedForTest(129, func(d *Delegated) { d.StakeChangedAt = 1000 })
	assert.True(t, IsTop128StakingNode(129, operator(129), 101))
	assert.False(t, IsTop128StakingNode(128, operator(128), 101))
}

func TestOperatorTieUsesFirstSignal(t *testing.T) {
	defer TakeWriterForTest()()

	logger.InitLogger()
	defer logger.CloseLogger()
	initTestStakingAccounts()

	// The later signal has the smaller address: only the first-signal rule
	// can pick the earlier one.
	var early, late common.Address
	early.ByteValue[0] = 2
	late.ByteValue[0] = 1
	assert.NoError(t, Stake(late.ByteValue, 1, common.MinStakingForNode, 100, 2000, true))
	assert.NoError(t, Stake(early.ByteValue, 1, common.MinStakingForNode, 100, 1000, true))
	RecordTouchedOperatorCandidates(100)

	// Both hold stake, so the first operator is a recorded change.
	from := 100 + common.OperatorChangeDelayBlocks
	assert.True(t, IsTop128StakingNode(1, early, from))
	assert.False(t, IsTop128StakingNode(1, late, from))
}

// Only delegated accounts that can sign nonces count towards the stake every
// consensus threshold divides by. Coins staked below the node minimum, with
// no operator, or outside the top 128 cannot vote, and counting them made
// two thirds unreachable as soon as they held more than a third.
func TestEligibleStakeExcludesAccountsThatCannotVote(t *testing.T) {
	defer TakeWriterForTest()()

	logger.InitLogger()
	defer logger.CloseLogger()
	initTestStakingAccounts()

	addrb := func(a byte) []byte {
		x := make([]byte, common.AddressLength)
		x[0] = a
		return x
	}
	min := common.MinStakingForNode
	// Two eligible validators.
	assert.NoError(t, Stake([common.AddressLength]byte(addrb(1)), 1, 3*min, 100, 1001, true))
	assert.NoError(t, Stake([common.AddressLength]byte(addrb(2)), 2, 3*min, 100, 1002, true))
	// Below the node minimum, with an operator.
	assert.NoError(t, Stake([common.AddressLength]byte(addrb(3)), 3, min-1, 100, 1003, true))
	// Plenty of stake but no operator.
	assert.NoError(t, Stake([common.AddressLength]byte(addrb(4)), 4, 4*min, 100, 1004, false))
	RecordTouchedOperatorCandidates(100)

	assert.Equal(t, int64(11*min-1), GetStakedInAllDelegatedAccounts())
	assert.Equal(t, int64(6*min), GetStakedInEligibleDelegatedAccounts(101))
	assert.True(t, IsEligibleDelegatedAccount(1, 101))
	assert.False(t, IsEligibleDelegatedAccount(3, 101))
	assert.False(t, IsEligibleDelegatedAccount(4, 101))
	assert.False(t, IsEligibleDelegatedAccount(0, 101))
	assert.False(t, IsEligibleDelegatedAccount(256, 101))

	// Both validators voting is now two thirds and more; against all staked
	// coins it was 6/11 - never enough.
	votes := int64(6 * min)
	assert.True(t, votes*3 >= GetStakedInEligibleDelegatedAccounts(101)*2)
	assert.False(t, votes*3 >= GetStakedInAllDelegatedAccounts()*2)
}

func TestEligibleStakeExcludesRankBeyond128(t *testing.T) {
	defer TakeWriterForTest()()

	logger.InitLogger()
	defer logger.CloseLogger()
	initTestStakingAccounts()

	for id := 1; id <= 129; id++ {
		var a [common.AddressLength]byte
		a[0] = byte(id)
		assert.NoError(t, Stake(a, id, common.MinStakingForNode, 100, int64(1000+id), true))
	}
	RecordTouchedOperatorCandidates(100)
	assert.Equal(t, 128*common.MinStakingForNode, GetStakedInEligibleDelegatedAccounts(101))
	assert.False(t, IsEligibleDelegatedAccount(129, 101))
}
