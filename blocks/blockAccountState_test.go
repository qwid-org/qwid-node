package blocks

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/stretchr/testify/assert"
)

func initTestAccounts() {
	account.ResetStateForTest()
}

func initTestStaking() {
	account.ResetStakingForTest()
}

func TestAddBalance(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()

	t.Run("add balance to new account", func(t *testing.T) {
		defer account.TakeWriterForTest()()

		initTestAccounts()
		addr := [common.AddressLength]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20}
		err := AddBalance(addr, 1000000)
		assert.NoError(t, err)
		assert.Equal(t, int64(1000000), account.GetBalance(addr))
	})

	t.Run("add balance to existing account", func(t *testing.T) {
		defer account.TakeWriterForTest()()

		initTestAccounts()
		addr := [common.AddressLength]byte{2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21}
		account.SetAccountForTest(account.Account{Address: addr, Balance: 500000})

		err := AddBalance(addr, 300000)
		assert.NoError(t, err)
		assert.Equal(t, int64(800000), account.GetBalance(addr))
	})

	t.Run("add negative amount (deduct)", func(t *testing.T) {
		defer account.TakeWriterForTest()()

		initTestAccounts()
		addr := [common.AddressLength]byte{3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22}
		account.SetAccountForTest(account.Account{Address: addr, Balance: 1000000})

		err := AddBalance(addr, -400000)
		assert.NoError(t, err)
		assert.Equal(t, int64(600000), account.GetBalance(addr))
	})

	t.Run("insufficient funds returns error", func(t *testing.T) {
		defer account.TakeWriterForTest()()
		initTestAccounts()
		addr := [common.AddressLength]byte{4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23}
		account.SetAccountForTest(account.Account{Address: addr, Balance: 100})

		err := AddBalance(addr, -500)
		assert.Error(t, err)
		// Balance should remain unchanged
		assert.Equal(t, int64(100), account.GetBalance(addr))
	})

	t.Run("exact deduction to zero succeeds", func(t *testing.T) {
		defer account.TakeWriterForTest()()

		initTestAccounts()
		addr := [common.AddressLength]byte{5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24}
		account.SetAccountForTest(account.Account{Address: addr, Balance: 1000})

		err := AddBalance(addr, -1000)
		assert.NoError(t, err)
		assert.Equal(t, int64(0), account.GetBalance(addr))
	})

	t.Run("add zero amount is no-op", func(t *testing.T) {
		defer account.TakeWriterForTest()()

		initTestAccounts()
		addr := [common.AddressLength]byte{6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25}
		account.SetAccountForTest(account.Account{Address: addr, Balance: 777})

		err := AddBalance(addr, 0)
		assert.NoError(t, err)
		assert.Equal(t, int64(777), account.GetBalance(addr))
	})
}

// TestAddBalanceConcurrentNoOverspend verifies AC-C1: many concurrent
// deductions against one account never drive the balance negative and never let
// more than the available balance be withdrawn.
func TestAddBalanceConcurrentNoOverspend(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()

	initTestAccounts()
	addr := [common.AddressLength]byte{9, 9, 9}
	const start = 100
	account.SetAccountForTest(account.Account{Address: addr, Balance: start})

	// 1000 goroutines each try to withdraw 1 unit; only `start` can succeed.
	const workers = 1000
	var wg sync.WaitGroup
	var success int64
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer account.TakeWriterForTest()()

			defer wg.Done()
			if err := AddBalance(addr, -1); err == nil {
				atomic.AddInt64(&success, 1)
			}
		}()
	}
	wg.Wait()

	assert.Equal(t, int64(start), atomic.LoadInt64(&success), "exactly start withdrawals should succeed")
	assert.GreaterOrEqual(t, account.GetBalance(addr), int64(0), "balance must never go negative")
	assert.Equal(t, int64(0), account.GetBalance(addr))
}

func TestGetSupplyInAccounts(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()

	t.Run("empty accounts returns zero", func(t *testing.T) {
		initTestAccounts()
		sum := account.Totals().Balances
		assert.Equal(t, int64(0), sum)
	})

	t.Run("sum of all balances", func(t *testing.T) {
		initTestAccounts()
		addr1 := [common.AddressLength]byte{10, 0}
		addr2 := [common.AddressLength]byte{11, 0}
		addr3 := [common.AddressLength]byte{12, 0}
		account.SetAccountForTest(account.Account{Address: addr1, Balance: 1000})
		account.SetAccountForTest(account.Account{Address: addr2, Balance: 2000})
		account.SetAccountForTest(account.Account{Address: addr3, Balance: 3000})

		sum := account.Totals().Balances
		assert.Equal(t, int64(6000), sum)
	})

	t.Run("single account", func(t *testing.T) {
		initTestAccounts()
		addr := [common.AddressLength]byte{20, 0}
		account.SetAccountForTest(account.Account{Address: addr, Balance: 9999999})

		sum := account.Totals().Balances
		assert.Equal(t, int64(9999999), sum)
	})
}

func TestGetSupplyInStakedAccounts(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()

	t.Run("empty staking returns zeros", func(t *testing.T) {
		initTestStaking()
		totals := account.Totals()
		assert.Equal(t, int64(0), totals.Staked)
		assert.Equal(t, int64(0), totals.Rewards)
	})

	t.Run("sum of staked and rewards", func(t *testing.T) {
		initTestStaking()
		addr1 := [common.AddressLength]byte{1, 0}
		addr2 := [common.AddressLength]byte{2, 0}

		account.SetStakingEntryForTest(1, account.StakingEntry{Staker: addr1, Stake: 1000000, Rewards: 50000})
		account.SetStakingEntryForTest(2, account.StakingEntry{Staker: addr2, Stake: 2000000, Rewards: 100000})

		totals := account.Totals()
		assert.Equal(t, int64(3000000), totals.Staked)
		assert.Equal(t, int64(150000), totals.Rewards)
	})
}
