package blocks

import (
	"bytes"
	"math"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

func TestDexShapeRefusedInVerify(t *testing.T) {
	k := registeredStageBKey(t)
	for _, tc := range []struct {
		op   int16
		c, k int64
		ok   bool
	}{
		{2, 5, 1, true}, {2, -1, 1, false}, {2, 5, -1, false}, {2, 0, 1, false}, {2, 5, 0, false},
		{3, 0, 1, true}, {3, 0, 0, false}, {4, 0, 1, true}, {4, 0, -1, false}, {5, 0, 1, true}, {5, 1, 1, false}, {5, 0, 0, false}, {6, 0, 1, false}, {1, 0, 1, false},
	} {
		tx := dexBuyOrder(k.addr, testAddress(0x77))
		tx.TxData.Recipient = common.GetDelegatedAccountAddress(512 + tc.op)
		tx.TxData.Amount = tc.c
		tx.TxData.OptData = transactionsDefinition.DexOrderOptData(tc.k, 0)
		tx.GasUsage = tx.MinGasUsage()
		k.sign(t, &tx)
		if got := verifyNow(tx); got != tc.ok {
			t.Fatalf("case %+v Verify %v", tc, got)
		}
	}
}

func TestFullExitKeepsPacing(t *testing.T) {
	defer account.TakeWriterForTest()()

	t.Cleanup(account.SnapshotStateForTest())
	account.ResetStateForTest()
	staker := testAddress(3).ByteValue
	account.SetStakingEntryForTest(1, account.StakingEntry{Staker: staker, Stake: common.MinStakingUser, Rewards: 7})
	const height = 100
	if err := account.Unstake(staker, 1, -common.MinStakingUser, height, 1000); err != nil {
		t.Fatal(err)
	}
	if err := account.WithdrawReward(staker, 1, -7, height); err != nil {
		t.Fatal(err)
	}
	window := common.MinNumberOfBlocksInStake
	for _, offset := range []int64{1, window - 1, window} {
		err := account.StakeChangeRefusal(staker, 1, common.MinStakingUser, height+offset)
		if offset == window && err != nil || offset < window && (err == nil || !strings.Contains(err.Error(), "staking must be delayed")) {
			t.Fatalf("stake at exit + %d: %v", offset, err)
		}
	}
}

func TestRewardSplitAccumulator(t *testing.T) {
	defer account.TakeWriterForTest()()

	t.Cleanup(account.SnapshotStateForTest())
	account.ResetStateForTest()
	op, other := testAddress(1).ByteValue, testAddress(2).ByteValue
	account.SetStakingEntryForTest(1, account.StakingEntry{Staker: op, Stake: 3})
	account.SetStakingEntryForTest(1, account.StakingEntry{Staker: other, Stake: 4})
	for h := int64(1); h <= 7; h++ {
		err := payProducerReward(1, op, 100, 200, h)
		if err != nil {
			t.Fatalf("height %d: %v", h, err)
		}
	}
	if d := account.GetDelegated(1); d.Acc != (account.U128{Hi: 80}) || !d.Rem.IsZero() || d.Unsettled != 560 {
		t.Fatalf("accumulator %+v", d)
	}
	if a, b := account.Withdrawable(1, op), account.Withdrawable(1, other); a != 380 || b != 320 {
		t.Fatalf("rewards = %d and %d", a, b)
	}
}

// An empty pool and a registered token are distinct states. Exercise the
// normal block path to capture the pre-3F withdrawal behaviour.
func TestDexWithdrawalFromAbsentPoolChargesOnlyFee(t *testing.T) {
	c := newSwitchChain(t)
	token := c.deployDirect(t, ivRuntime(append(ivTokenCases(), ivRuns([]byte{0, 0, 0, 0}, stopRuntime))), 1)
	StateMutex.Lock()
	State.RegisterNewToken(token, "T", "T", 8, 0)
	State.ResetTransient()
	StateMutex.Unlock()
	c.sealParent(t)
	if got := account.PoolCountForTest(); got != 0 {
		t.Fatalf("fixture has %d pools", got)
	}
	tx := dexBuyOrder(c.x.addr, token)
	tx.Height = c.parent.GetHeader().Height
	tx.TxData.Recipient = common.GetDelegatedAccountAddress(517)
	tx.GasUsage = tx.MinGasUsage()
	c.x.sign(t, &tx)
	before := balanceOf(t, c.x.addr)
	sealed := realBlock(t, c.opA, tx.Height+1, c.parent, nil, seedOf(1), tx)
	if _, err := applyRealBlock(t, sealed, c.parent); err != nil {
		t.Fatal(err)
	}
	if want, got := before-feeOf(t, tx), balanceOf(t, c.x.addr); got != want {
		t.Fatalf("sender balance %d, want %d", got, want)
	}
	if p := account.GetPool(token.ByteValue); p != (account.Pool{}) || account.GetShares(token.ByteValue, c.x.addr.ByteValue) != 0 || account.PoolCountForTest() != 0 {
		t.Fatalf("withdrawal from absent pool wrote state: %+v", p)
	}
}

func TestSenderFundedInSameBlockRefused(t *testing.T) {
	for _, kind := range []string{"transfer", "call", "dex"} {
		t.Run(kind, func(t *testing.T) {
			c := newSwitchChain(t)
			fresh := anotherRegisteredKey(t)
			parent := parentAt(t, 99)
			funding := signedTx(t, c.x, fresh.addr, 10_000_000, 99, 1)
			tx := signedTx(t, fresh, testAddress(0x71), 1, 99, 2)
			switch kind {
			case "call":
				tx.TxData.OptData = []byte{1, 2, 3, 4}
			case "dex":
				tx = dexBuyOrder(fresh.addr, testAddress(0x71))
				tx.Height = 99
			}
			tx.GasUsage = tx.MinGasUsage()
			fresh.sign(t, &tx)
			_, _, err := CheckBlockTransfers(childOf(parent, pooled(t, funding, tx)...), parent, nil, true, NoAttestationSettlement(parent))
			if err == nil || !strings.Contains(err.Error(), "no account found") {
				t.Fatalf("expected unknown sender, got %v", err)
			}
		})
	}
}

func TestFeesNotPaidToProducerToday(t *testing.T) {
	c := newSwitchChain(t)
	c.sealParent(t)
	h := c.parent.GetHeader().Height
	recipient := testAddress(0x99)
	tx := signedTx(t, c.x, recipient, 100, h, 5)
	before := account.Totals()
	sender := balanceOf(t, c.x.addr)
	fee := feeOf(t, tx)
	sealed := realBlock(t, c.opA, h+1, c.parent, nil, seedOf(1), tx)
	applied, err := applyRealBlock(t, sealed, c.parent)
	if err != nil {
		t.Fatal(err)
	}
	after := account.Totals()
	minted := account.GetReward(c.parent.GetBlockSupply())
	if after.Rewards-before.Rewards != minted || applied.BlockFee-c.parent.BlockFee != fee || sender-balanceOf(t, c.x.addr) != fee+100 || balanceOf(t, recipient) != 100 || before.Balances-after.Balances != fee {
		t.Fatalf("fee %d, minted %d, totals %+v -> %+v, block fee %d", fee, minted, before, after, applied.BlockFee)
	}
}

func TestZeroBalanceStakerCanUnstakeAndWithdraw(t *testing.T) {
	k, parent := stakingFixture(t)
	account.SetAccountForTest(account.Account{Address: k.addr.ByteValue})
	if account.AccountStored(k.addr.ByteValue) {
		t.Fatal("staker retained a native account")
	}
	const reward = int64(1_000_000)
	account.SetStakingEntryForTest(1, account.StakingEntry{Staker: k.addr.ByteValue, Stake: common.MinStakingUser, Rewards: reward})
	unstake := signedTx(t, k, common.GetDelegatedAccountAddress(1), -common.MinStakingUser, 99, 1)
	withdraw := signedTx(t, k, common.GetDelegatedAccountAddress(257), -reward, 99, 2)
	_, _, err := CheckBlockTransfers(childOf(parent, pooled(t, unstake, withdraw)...), parent, nil, true, NoAttestationSettlement(parent))
	if err != nil {
		t.Fatal(err)
	}
	applyAll(t, unstake, withdraw)
	if got, want := balanceOf(t, k.addr), common.MinStakingUser+reward-feeOf(t, unstake)-feeOf(t, withdraw); got != want {
		t.Fatalf("balance %d, want %d", got, want)
	}
}

func TestDexStateRefusalIsPaidSkip(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		op                   int16
		coins, tokens, limit int64
		reason               string
	}{
		{"unregistered", 3, 0, 1, 0, "no token"},
		{"empty pool", 3, 0, 1, 0, "pool is empty"},
		{"whole pool buy", 3, 0, 10, 0, "cannot buy"},
		{"overflow", 3, 0, 9, 0, "does not fit"},
		{"sender coins", 3, 0, 9, 0, "not enough coins in account"},
		{"reserved spend", 3, 0, 9, 0, "beside the sender"},
		{"too many shares", 5, 0, 12, 0, "too few shares"},
		{"limit", 3, 0, 2, 1, "price limit"},
		{"sender tokens", 2, 101, 101, 0, "not enough tokens in account"},
		{"first deposit below minimum", 2, 10, 10, 0, "mints no representable shares"},
		{"rounds to zero shares", 2, 1, 1, 0, "mints no representable shares"},
		{"transfer reverts", 2, 5, 2, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newSwitchChain(t)
			runtime := ivRuntime(append(ivTokenCases(ivReturns(common.SelectorBalanceOf, ivWord(100))),
				ivRuns(common.SelectorTransfer, common.Hex2Bytes("634e487b7160e01b600052601160045260246000fd")))) // Panic(0x11)
			token := ivDeploy(t, c.x.addr, runtime, 1)
			if tc.name != "unregistered" {
				StateMutex.Lock()
				State.RegisterNewToken(token, "T", "T", 8, 0)
				StateMutex.Unlock()
			}
			if tc.name != "empty pool" && tc.name != "first deposit below minimum" {
				coins := int64(10)
				switch tc.name {
				case "rounds to zero shares":
					coins = 1000000
				case "overflow":
					coins = math.MaxInt64
				case "sender coins":
					coins = 1_000_000_000_000
				case "reserved spend":
					coins = 100_000
				}
				account.SetPoolForTest(token.ByteValue, account.Pool{CoinPool: coins, TokenPool: 10, TotalShares: 2000})
			}
			dex := common.GetDexAccountAddress()
			dexBalance := int64(10)
			if tc.name == "pool reserve" {
				dexBalance = 100
			}
			if tc.name == "reserved spend" {
				setBalance(c.x.addr, 900_000)
			}
			setBalance(dex, dexBalance)
			c.sealParent(t)
			tx := dexBuyOrder(c.x.addr, token)
			tx.Height = c.parent.GetHeader().Height
			tx.TxData.Recipient = common.GetDelegatedAccountAddress(512 + tc.op)
			tx.TxData.Amount = tc.coins
			tx.TxData.OptData = transactionsDefinition.DexOrderOptData(tc.tokens, tc.limit)
			tx.GasUsage = tx.MinGasUsage()
			c.x.sign(t, &tx)
			pool := account.GetPool(token.ByteValue)
			count := account.PoolCountForTest()
			before := balanceOf(t, c.x.addr)
			bl := realBlock(t, c.opA, tx.Height+1, c.parent, nil, seedOf(1), tx)
			_, _, _, _, _, err := GenerateOptDataDEX(tx, int(tc.op), feeOf(t, tx), bl)
			if tc.reason == "" && err != nil || tc.reason != "" && (err == nil || !strings.Contains(err.Error(), tc.reason)) {
				t.Fatalf("order pricing: %v, want %q", err, tc.reason)
			}
			if _, err := applyRealBlock(t, bl, c.parent); err != nil {
				t.Fatal(err)
			}
			archived, err := transactionsDefinition.LoadFromDBPoolTx(common.TransactionDBPrefix[:], tx.Hash.GetBytes())
			if err != nil {
				t.Fatal(err)
			}
			if status, reason := archived.ExecutionResult(); status != "failed" || reason == "" || !strings.Contains(reason, tc.reason) {
				t.Fatalf("archived DEX outcome %q: %q, want failure containing %q", status, reason, tc.reason)
			}
			if tc.name == "transfer reverts" && !strings.HasSuffix(string(bytes.SplitN(archived.OutputLogs, []byte("\n"), 2)[0]), "failed: execution reverted: panic 0x11 (arithmetic overflow or underflow)") {
				t.Fatalf("the token's message is missing: %q", archived.OutputLogs)
			}
			if balanceOf(t, c.x.addr) != before-feeOf(t, tx) || balanceOf(t, dex) != dexBalance || account.PoolCountForTest() != count || account.GetPool(token.ByteValue) != pool || account.GetShares(token.ByteValue, c.x.addr.ByteValue) != 0 {
				t.Fatal("skipped order moved funds or altered the pool")
			}
		})
	}
}

func TestDexAccountBalanceVsPools(t *testing.T) {
	c := newSwitchChain(t)
	c.sealParent(t)
	r := applyDexTrade(t, c.opA, c.x, c.parent, nil, 1)
	parent := r.sealed[len(r.sealed)-1]
	h := parent.GetHeader().Height
	parent, err := LoadBlock(h)
	if err != nil {
		t.Fatal(err)
	}
	dex := common.GetDexAccountAddress()
	coins := account.GetPool(r.token.ByteValue).CoinPool
	if got := balanceOf(t, dex); got != coins {
		t.Fatalf("after the trades: shared account %d, pool reserve %d", got, coins)
	}
	withdraw := dexBuyOrder(c.x.addr, r.token)
	withdraw.TxParam.Nonce = 119
	withdraw.Height = h
	withdraw.TxData.Recipient = common.GetDelegatedAccountAddress(517)
	withdraw.TxData.OptData = transactionsDefinition.DexOrderOptData(1000, 0)
	withdraw.GasUsage = 800_000
	c.x.sign(t, &withdraw)
	after, err := applyRealBlock(t, realBlock(t, c.opA, h+1, parent, seedOf(5), seedOf(6), withdraw), parent)
	if err != nil {
		t.Fatal(err)
	}
	archived, err := transactionsDefinition.LoadFromDBPoolTx(common.TransactionDBPrefix[:], withdraw.Hash.GetBytes())
	if err != nil {
		t.Fatal(err)
	}
	if status, reason := archived.ExecutionResult(); status != "completed" || reason != "" {
		t.Fatalf("withdrawal outcome %q: %q", status, reason)
	}
	reserve := account.GetPool(r.token.ByteValue).CoinPool
	if reserve >= coins || balanceOf(t, dex) != reserve {
		t.Fatalf("withdrawal left shared balance %d and reserve %d (previously %d)", balanceOf(t, dex), reserve, coins)
	}
	// Anyone may transfer to the shared address outside an order.
	donation := signedTx(t, c.x, dex, 23, h+1, 120)
	sealed := realBlock(t, c.opA, h+2, after, seedOf(6), seedOf(7), donation)
	if _, err := applyRealBlock(t, sealed, after); err != nil {
		t.Fatal(err)
	}
	if got := balanceOf(t, dex); got != reserve+23 || account.GetPool(r.token.ByteValue).CoinPool != reserve {
		t.Fatalf("after a direct transfer: shared account %d, pool reserve %d", got, reserve)
	}
}

func TestLockScheduleAndMinimumsPinned(t *testing.T) {
	locked := 2 * common.MaxLockBlocks
	if err := account.LockScheduleRefusal(locked, 2); err != nil {
		t.Fatal(err)
	}
	if err := account.LockScheduleRefusal(locked, 1); err == nil {
		t.Fatal("release below minimum accepted")
	}
	saved := common.AttestationSlots
	t.Cleanup(func() { common.AttestationSlots = saved })
	for _, slots := range []int{0, 1} {
		common.AttestationSlots = int64(slots)
		want := common.MinStakingUser
		if slots != 0 && common.MinStakingForAttester < want {
			want = common.MinStakingForAttester
		}
		if MinOwnStake(false) != common.MinStakingUser || MinOwnStake(true) != want {
			t.Fatalf("minima for %d slots: %d / %d", slots, MinOwnStake(false), MinOwnStake(true))
		}
	}
}

func TestAbsentVersusZeroToday(t *testing.T) {
	defer account.TakeWriterForTest()()

	o := newOpeningIdentity(t)
	opening := o.opening(t, o.k1, true, o.k2.addr, nil, 31)
	account.ResetStateForTest()
	if transactionsDefinition.HeldPoolOf(opening, account.Account{}) != transactionsDefinition.HeldNone || !transactionsDefinition.OpensAccount(opening, 99) {
		t.Fatal("opening an absent identity must be unheld")
	}
	if account.Unstake(o.id.ByteValue, 1, -1, 100, 1000) == nil || account.WithdrawReward(o.id.ByteValue, 1, -1, 100) == nil {
		t.Fatal("released value from a missing staking entry")
	}
	c := newSwitchChain(t)
	c.sealParent(t)
	fresh := testAddress(0x71)
	tx := signedTx(t, c.x, fresh, 0, c.parent.GetHeader().Height, 1)
	if _, err := applyRealBlock(t, realBlock(t, c.opA, tx.Height+1, c.parent, nil, seedOf(1), tx), c.parent); err != nil {
		t.Fatal(err)
	}
	if got := balanceOf(t, fresh); got != 0 || account.AccountStored(fresh.ByteValue) {
		t.Fatalf("recipient balance %d", got)
	}
}

func TestDexAddWithZeroSideInvalidatesBlock(t *testing.T) {
	c := newSwitchChain(t)
	runtime := ivRuntime(append(ivTokenCases(ivReturns(common.SelectorBalanceOf, ivWord(100))), ivReturns(common.SelectorTransfer, ivWord(1))))
	token := ivDeploy(t, c.x.addr, runtime, 1)
	StateMutex.Lock()
	State.RegisterNewToken(token, "T", "T", 8, 0)
	StateMutex.Unlock()
	c.sealParent(t)
	tx := dexBuyOrder(c.x.addr, token)
	tx.Height = c.parent.GetHeader().Height
	tx.TxData.Recipient = common.GetDelegatedAccountAddress(514)
	tx.TxData.OptData = transactionsDefinition.DexOrderOptData(3, 0)
	tx.GasUsage = tx.MinGasUsage()
	c.x.sign(t, &tx)
	sealed := realBlock(t, c.opA, tx.Height+1, c.parent, nil, seedOf(1), tx)
	if _, err := applyRealBlock(t, sealed, c.parent); err == nil {
		t.Fatal("block carrying zero-side deposit was accepted")
	}
}
