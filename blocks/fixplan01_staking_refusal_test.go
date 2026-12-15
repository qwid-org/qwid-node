package blocks

import (
	"fmt"
	"math"
	"math/rand"
	"sort"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Fix plan 01 C1 (review F11): StakingRefusal is the body of the 731543a
// CheckStakingTransaction moved unchanged. frozenCheckStaking731543a is that
// body as it stood at 731543a - every read in the same order - with each
// "return false" labelled and the log lines dropped; its verdict is the
// 731543a verdict. The differential test below compares it with the product
// predicate over a generated table and fails on any difference, panics (a
// registry read fault) included.
func frozenCheckStaking731543a(tx transactionsDefinition.Transaction, staked int64, balance int64, block Block) (bool, string) {
	fee, err := tx.CalcFee()
	if err != nil {
		return false, "fee"
	}
	amount := tx.TxData.Amount
	address := tx.GetSenderAddress()
	operational := len(tx.TxData.OptData) > 0
	total, ok := common.AddInt64Checked(fee, amount)
	if !ok || total == math.MinInt64 {
		return false, "fee+amount overflow"
	}
	if left, ok := common.AddInt64Checked(balance, -total); !ok || left < 0 {
		return false, "funds"
	}
	addressRecipient := tx.TxData.Recipient
	var n int
	if tx.GetLockedAmount() > 0 {
		n, err = account.IntDelegatedAccountFromAddress(tx.TxData.DelegatedAccountForLocking)
		if n <= 0 || n >= 256 || err != nil {
			return false, "lock account"
		}
	} else {
		n, err = account.IntDelegatedAccountFromAddress(addressRecipient)
	}
	if !account.SenderKnown(address.ByteValue, tx.StakeReleaseID()) {
		return false, "sender unknown"
	}
	if n > 0 && n < 256 {
		if err := LockRefusal(tx); err != nil {
			return false, "lock from policy account"
		}
		if !isThirdPartyLock(tx) {
			if err := account.StakeChangeRefusal(address.ByteValue, n, amount, block.GetHeader().Height); err != nil {
				return false, "stake change"
			}
		}
		if operational && amount > 0 {
			has, kerr := pubkeys.HasOperatorKeysAsOf(tx.GetSenderAddress(), common.SigName(), common.SigName2(), block.GetHeader().Height-1)
			transactionsDefinition.RaiseRegistryFault(kerr)
			if kerr != nil || !has {
				return false, "operator keys"
			}
		}
		if tx.GetLockedAmount() > 0 {
			if amount <= 0 {
				return false, "lock withdrawal"
			}
			if amount < common.MinStakingUser && amount > 0 {
				return false, "lock below minimum"
			}
			if tx.GetLockedAmount() > amount {
				return false, "locked above amount"
			}
			if err := transactionsDefinition.LockScheduleRefusal(tx.GetLockedAmount(), tx.GetReleasePerBlock()); err != nil {
				return false, "lock schedule"
			}
		} else {
			accStaking := account.GetStakingEntry(n, address.ByteValue)
			minStake := MinOwnStake(operational)
			minBalance := MinOwnStake(operational || accStaking.Operational)
			if amount < minStake && amount > 0 {
				return false, "stake below minimum"
			}
			left, ok := common.AddInt64Checked(staked, amount)
			if !ok || (left < minBalance && left != 0) {
				return false, "staked left"
			}
		}
	}
	if n >= 256 && n < 512 {
		rewards := account.Withdrawable(n%256, address.ByteValue)
		if amount >= 0 {
			return false, "reward not a withdrawal"
		}
		if rewards+amount < 0 {
			return false, "rewards"
		}
	}
	return true, ""
}

// stakingCaseVerdict runs f and reports its verdict or that it panicked.
func stakingCaseVerdict(f func() bool) (ok, panicked bool) {
	defer func() {
		if recover() != nil {
			ok, panicked = false, true
		}
	}()
	return f(), false
}

// TestStakingRefusalMatchesFrozenCheck is the differential test of review
// F11: a generated table over the amount around both minima, locks and
// release rates, the staked balance, the running balance, the operational
// flag, attestations on and off, delegated accounts 0, 1, 255, 256, 257, 511
// and 512, own and third-party locks, pacing, the operator's keys, a sender
// with a policy in force, an unknown sender and registry read faults. Every
// frozen refusal reason and the accepting classes must be reached, or the
// table proves nothing.
func TestStakingRefusalMatchesFrozenCheck(t *testing.T) {
	op := registeredStageBKey(t) // both keys registered: HasOperatorKeysAsOf is true
	plain := common.Address{ByteValue: [common.AddressLength]byte{0xA1, 0x01}}
	ghost := common.Address{ByteValue: [common.AddressLength]byte{0xA1, 0x02}}
	policy := common.Address{ByteValue: [common.AddressLength]byte{0xA1, 0x03}}
	other := common.Address{ByteValue: [common.AddressLength]byte{0xA1, 0x04}}
	senders := []common.Address{op.addr, plain, ghost, policy}

	savedSlots, savedMin := common.AttestationSlots, common.MinStakingForAttester
	t.Cleanup(func() { common.AttestationSlots, common.MinStakingForAttester = savedSlots, savedMin })

	const height = 100
	block := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: height}}}
	msu := common.MinStakingUser
	att := int64(1_000_000_000) // the shipped min_staking_for_attester (10 QWD)
	const fee = 30_000          // GasPrice 1 x GasUsage 30,000

	accounts := []int{0, 1, 3, 255, 256, 257, 259, 511, 512}
	lockAccounts := []int{0, 1, 3, 255, 256, 257}
	amounts := []int64{math.MinInt64, -common.MaxTotalSupply, -2 * msu, -msu - 1, -msu, -msu + 1, -msu + att, -msu + att - 1,
		-msu / 2, -att, -fee, -1, 0, 1, att - 1, att, msu - 1, msu, msu + 1, 2 * msu, math.MaxInt64}
	stakes := []int64{0, 1, att - 1, att, msu - 1, msu, msu + att, 2 * msu, math.MaxInt64 / 2}
	balances := []int64{0, fee - 1, fee, msu, msu + fee, 3 * msu, math.MaxInt64}
	lockeds := []int64{0, 1, att, msu - 1, msu, 2 * msu, math.MaxInt64}
	rewardsSet := []int64{0, 1, fee, msu}
	lastHeights := []int64{0, 10, height - common.MinNumberOfBlocksInStake, height - common.MinNumberOfBlocksInStake + 1, height - 1}
	delegated := func(n int) common.Address {
		if n == 0 {
			return common.Address{}
		}
		return common.GetDelegatedAccountAddress(int16(n))
	}

	rng := rand.New(rand.NewSource(731543))
	pick := func(xs []int64) int64 { return xs[rng.Intn(len(xs))] }
	reasons := map[string]int{}
	classes := map[string]int{}
	cases, panics := 0, 0

	run := func(fault bool) {
		sender := senders[rng.Intn(len(senders))]
		// Accounts: the sender stored (but the ghost), the policy sender with
		// an escrow in force.
		account.ResetStakingForTest()
		for _, a := range []common.Address{op.addr, plain, policy, other} {
			acc := account.Account{Address: a.ByteValue, Balance: 5 * msu}
			if a == policy {
				acc.TransactionDelay = 10
			}
			account.SetAccountForTest(acc)
		}
		if rng.Intn(2) == 0 {
			common.AttestationSlots, common.MinStakingForAttester = 254, att
		} else {
			common.AttestationSlots, common.MinStakingForAttester = 0, att
		}

		tx := transactionsDefinition.Transaction{
			TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender, SendingTime: 1, Nonce: 1},
			Height:  height, GasPrice: 1, GasUsage: fee,
		}
		switch rng.Intn(20) {
		case 0:
			tx.GasPrice = -1 // CalcFee fails
		case 1:
			tx.GasPrice, tx.GasUsage = math.MaxInt64, 2 // fee overflows
		}
		tx.TxData.Amount = pick(amounts)
		if rng.Intn(3) == 0 {
			tx.TxData.OptData = []byte{1} // operational
		}
		entryN := 0
		if rng.Intn(3) == 0 { // a lock, own or into another staker's entry
			tx.TxData.LockedAmount = pick(lockeds)
			tx.TxData.ReleasePerBlock = []int64{0, 1, tx.TxData.LockedAmount, tx.TxData.LockedAmount / common.MaxLockBlocks}[rng.Intn(4)]
			ln := lockAccounts[rng.Intn(len(lockAccounts))]
			tx.TxData.DelegatedAccountForLocking = delegated(ln)
			if rng.Intn(2) == 0 {
				tx.TxData.Recipient = sender
			} else {
				tx.TxData.Recipient = other
			}
			if rng.Intn(4) == 0 {
				tx.TxData.Amount = tx.TxData.LockedAmount // the common shape
			}
			entryN = ln
		} else {
			n := accounts[rng.Intn(len(accounts))]
			switch rng.Intn(10) {
			case 0:
				tx.TxData.Recipient = other
			default:
				tx.TxData.Recipient = delegated(n)
			}
			entryN = n % 256
		}
		if entryN >= 1 && entryN <= 255 {
			for _, staker := range []common.Address{sender, other} {
				if rng.Intn(4) == 0 {
					continue
				}
				e := account.StakingEntry{
					Staker:          staker.ByteValue,
					Stake:           pick(stakes),
					Rewards:         pick(rewardsSet),
					LastStakeHeight: pick(lastHeights),
				}
				if e.Stake > 0 {
					e.Operational = rng.Intn(2) == 0
				}
				if e.Stake > 1 && rng.Intn(3) == 0 { // a lock still locking part of the stake
					locked := e.Stake / 2
					from := other.ByteValue
					if rng.Intn(2) == 0 {
						from = staker.ByteValue
					}
					e.Locks = []account.Lock{{Amount: locked, Release: 1, InitBlock: height - 10, Sender: from}}
				}
				account.SetStakingEntryForTest(entryN, e)
			}
		}
		staked, bal := pick(stakes), pick(balances)

		var stop func()
		if fault {
			stop = failReadsFor(t, registryFaultPrefixes...)
		}
		var reason string
		want, wantPanic := stakingCaseVerdict(func() bool {
			ok, r := frozenCheckStaking731543a(tx, staked, bal, block)
			reason = r
			return ok
		})
		got, gotPanic := stakingCaseVerdict(func() bool { return CheckStakingTransaction(tx, staked, bal, block) })
		var refusal error
		pure, purePanic := stakingCaseVerdict(func() bool {
			refusal = StakingRefusal(tx, staked, bal, block.GetHeader().Height)
			return refusal == nil
		})
		if stop != nil {
			stop()
		}
		cases++
		if want != got || wantPanic != gotPanic || want != pure || wantPanic != purePanic {
			t.Fatalf("case %d: frozen 731543a verdict %v (panic %v, %q), CheckStakingTransaction %v (panic %v), StakingRefusal %v (panic %v, %v)\ntx %+v\nstaked %d balance %d slots %d",
				cases, want, wantPanic, reason, got, gotPanic, pure, purePanic, refusal, tx.TxData, staked, bal, common.AttestationSlots)
		}
		switch {
		case wantPanic:
			panics++
		case !want:
			reasons[reason]++
		default:
			n, _ := account.IntDelegatedAccountFromAddress(tx.TxData.Recipient)
			switch {
			case tx.TxData.LockedAmount > 0 && tx.TxData.Recipient == sender:
				classes["own lock"]++
			case tx.TxData.LockedAmount > 0:
				classes["third-party lock"]++
			case n >= 1 && n < 256 && tx.TxData.Amount > 0:
				classes["stake"]++
			case n >= 1 && n < 256:
				classes["unstake"]++
			case n >= 256 && n < 512:
				classes["withdrawal"]++
			default:
				classes["not staking"]++
			}
		}
	}
	for i := 0; i < 60_000; i++ {
		run(false)
	}
	for i := 0; i < 600; i++ {
		run(true)
	}

	want := []string{"fee", "fee+amount overflow", "funds", "lock account", "sender unknown", "lock from policy account",
		"stake change", "operator keys", "lock withdrawal", "lock below minimum", "locked above amount", "lock schedule",
		"stake below minimum", "staked left", "reward not a withdrawal", "rewards"}
	for _, r := range want {
		if reasons[r] == 0 {
			t.Errorf("no generated case reached the refusal %q", r)
		}
	}
	for _, c := range []string{"own lock", "third-party lock", "stake", "unstake", "withdrawal", "not staking"} {
		if classes[c] == 0 {
			t.Errorf("no generated case is an accepted %s", c)
		}
	}
	if panics == 0 {
		t.Error("no generated case reached the registry read fault")
	}
	keys := make([]string, 0, len(reasons))
	for r := range reasons {
		keys = append(keys, r)
	}
	sort.Strings(keys)
	var line string
	for _, r := range keys {
		line += fmt.Sprintf(" %q=%d", r, reasons[r])
	}
	t.Logf("%d cases, identical verdicts; refusals:%s; accepted %v; registry faults %d", cases, line, classes, panics)
}
