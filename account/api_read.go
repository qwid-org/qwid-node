package account

// Stage 3F Task 5: the read side of the section-15 API, still over today's
// maps. Every function takes the lock the maps use today (RLock) and returns
// copies, never the live map or a pointer into it. Later tasks change the
// implementation, not the signatures.

import (
	"math"
	"sort"

	"github.com/qwid-org/qwid-node/common"
)

// cloneAccount copies every slice of a, so the result shares nothing with the
// stored value.
func cloneAccount(a Account) Account {
	if a.MultiSignAddresses != nil {
		a.MultiSignAddresses = append([][common.AddressLength]byte(nil), a.MultiSignAddresses...)
	}
	if a.PendingMultiSignAddresses != nil {
		a.PendingMultiSignAddresses = append([][common.AddressLength]byte(nil), a.PendingMultiSignAddresses...)
	}
	if a.TransactionsSender != nil {
		a.TransactionsSender = append([]common.Hash(nil), a.TransactionsSender...)
	}
	if a.TransactionsRecipient != nil {
		a.TransactionsRecipient = append([]common.Hash(nil), a.TransactionsRecipient...)
	}
	return a
}

// GetAccount is the stored account at addr with today's promoteMatured(height)
// applied to the COPY; the default account with Address = addr if absent.
func GetAccount(addr [common.AddressLength]byte, height int64) Account {
	accountsRWMutex.RLock()
	a := nativeAccounts.normalised(addr, height)
	c := nativeAccounts.counters(addr)
	a.SentCount, a.ReceivedCount = c.Sent, c.Received
	accountsRWMutex.RUnlock()
	return a
}

// entryFromOld converts today's staking record to the Task 3 entry. Deposits
// are the positive details at heights > 0 within the last
// MaxScheduleItems heights of the entry's newest detail, summed per height.
func entryFromOld(sa StakingAccount) StakingEntry {
	e := StakingEntry{
		Staker:           sa.Address,
		Stake:            sa.StakedBalance,
		Rewards:          sa.StakingRewards,
		LastStakeHeight:  sa.LastStakeHeight,
		Operational:      sa.OperationalAccount,
		OperationalSince: sa.OperationalSince,
	}
	for i := range sa.LockedAmount {
		e.Locks = append(e.Locks, Lock{
			Amount:    sa.LockedAmount[i],
			Release:   sa.ReleasePerBlock[i],
			InitBlock: sa.LockedInitBlock[i],
			Sender:    sa.LockSenderOf(i),
			Slots:     sa.LockSlotsOf(i),
		})
	}
	e.Deposits = sa.entryDeposits()
	return e
}

func (sa *StakingAccount) entryDeposits() []HeightAmount {
	if sa.StakingDetails == nil {
		return append([]HeightAmount(nil), sa.deposits...)
	}
	var deposits []HeightAmount
	newest := int64(0)
	for h := range sa.StakingDetails {
		if h > newest {
			newest = h
		}
	}
	for h, details := range sa.StakingDetails {
		if h <= 0 || h <= newest-testDepositSpan {
			continue
		}
		if amt := positiveDeposits(details); amt != 0 {
			deposits = append(deposits, HeightAmount{Height: h, Amount: amt})
		}
	}
	sort.Slice(deposits, func(i, j int) bool { return deposits[i].Height < deposits[j].Height })
	return deposits
}

// testDepositSpan is the 37-height window of a record's deposits (design:
// at most 37 schedule/deposit items).
const testDepositSpan = 37

// GetStakingEntry is the entry of staker in delegated account n; the default
// (Staker set) if absent.
func GetStakingEntry(n int, staker [common.AddressLength]byte) StakingEntry {
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	if !inView(n) {
		return StakingEntry{Staker: staker}
	}
	return liveStaking.entry(n, staker)
}

// GetDelegated is the aggregates of delegated account n: Total and Stakers by
// a walk of its entries (Stakers counts the entries holding stake), Schedule
// empty until Task 15.
func GetDelegated(n int) Delegated {
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	return delegatedLocked(n)
}

func delegatedLocked(n int) Delegated {
	if n < 0 || n >= len(stakingState) {
		return Delegated{}
	}
	d := liveStaking.delegated[n]
	d.Schedule = append([]HeightAmount(nil), d.Schedule...)
	return d
}

// Totals reads the committed supply. Assertion builds compare it with a recount.
func Totals() SupplyTotals {
	if assertBalances {
		stakingRWMutex.RLock()
		defer stakingRWMutex.RUnlock()
	}
	accountsRWMutex.RLock()
	defer accountsRWMutex.RUnlock()
	s := nativeAccounts.supplyTotals()
	if assertBalances {
		nativeAccounts.checkedTotal()
		staked, rewards := liveStaking.recount()
		if s.Staked != staked || s.Rewards != rewards {
			panic("staking supply differs from entry recount")
		}
	}
	return s
}

// GetPool is the DEX pool of token; TotalShares is 0 until Task 20.
func GetPool(token [common.AddressLength]byte) Pool {
	dexRWMutex.RLock()
	defer dexRWMutex.RUnlock()
	d := dexState.AllDexAccounts[token]
	return Pool{CoinPool: d.CoinPool, TokenPool: d.TokenPool}
}

// LockedRemainder is what lock i still holds at height (StakingAccount's
// rule: saturating at 0 once the age reaches ceil(Amount / Release); a lock
// made after height holds everything, one without a release never releases).
func (e StakingEntry) LockedRemainder(i int, height int64) int64 {
	l := e.Locks[i]
	if l.Amount <= 0 {
		return 0
	}
	age := height - l.InitBlock
	if age <= 0 || l.Release <= 0 {
		return l.Amount
	}
	if age > (l.Amount-1)/l.Release {
		return 0
	}
	return l.Amount - age*l.Release
}

// LockedTotal is the sum of the remainders of every lock at height,
// saturating at math.MaxInt64.
func (e StakingEntry) LockedTotal(height int64) int64 {
	total := int64(0)
	for i := range e.Locks {
		var ok bool
		if total, ok = common.AddInt64Checked(total, e.LockedRemainder(i, height)); !ok {
			return math.MaxInt64
		}
	}
	return total
}

// OwnStake is the stake at height less the remainders of the locks another
// address paid in; never negative, 0 when that sum overflows.
func (e StakingEntry) OwnStake(height int64) int64 {
	foreign := int64(0)
	for i := range e.Locks {
		if e.Locks[i].Sender == e.Staker {
			continue
		}
		var ok bool
		if foreign, ok = common.AddInt64Checked(foreign, e.LockedRemainder(i, height)); !ok {
			return 0
		}
	}
	if foreign >= e.Stake {
		return 0
	}
	return e.Stake - foreign
}
