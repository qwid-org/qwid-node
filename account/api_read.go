package account

// Stage 3F Task 5: the read side of the section-15 API, still over today's
// maps. Every function takes the lock the maps use today (RLock) and returns
// copies, never the live map or a pointer into it. Later tasks change the
// implementation, not the signatures.

import (
	"fmt"
	"math"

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
	defer accountsRWMutex.RUnlock()
	return generationRead(nativeAccounts.kv, func() Account {
		a := nativeAccounts.normalised(addr, height)
		c := nativeAccounts.counters(addr)
		a.SentCount, a.ReceivedCount = c.Sent, c.Received
		return a
	})
}

// entryFromOld takes the fields used by the transitional staking operations.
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
	e.Deposits = append([]HeightAmount(nil), sa.deposits...)
	return e
}

// ActiveLocks excludes fully released locks at the candidate height.
func (e StakingEntry) ActiveLocks(height int64) (counts LockCounts) {
	for i, l := range e.Locks {
		if e.LockedRemainder(i, height) > 0 {
			counts.Total++
			if l.Sender != e.Staker {
				counts.Foreign++
			}
		}
	}
	return
}

type LockCounts struct{ Total, Foreign int }

func (c LockCounts) CanAdd(foreign bool) bool {
	return c.Total < common.MaxActiveLocks && (!foreign || c.Foreign < common.MaxForeignLocks)
}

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
	if n < 0 || n >= len(liveStaking.delegated) {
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

// BalancesFromStore enumerates the accounts of an offline view at its chosen height.
func BalancesFromStore(kv KV) (map[[common.AddressLength]byte]int64, error) {
	out := map[[common.AddressLength]byte]int64{}
	var after []byte
	for {
		keys, vals, err := kv.Scan(TypeAccount, nil, after, 256)
		if err != nil {
			return nil, err
		}
		for i, key := range keys {
			if len(key) != common.AddressLength {
				return nil, fmt.Errorf("invalid account key %x", key)
			}
			a, err := DecodeAccount([common.AddressLength]byte(key), vals[i])
			if err != nil {
				return nil, err
			}
			out[a.Address] = a.Balance
		}
		if len(keys) < 256 {
			break
		}
		after = keys[len(keys)-1]
	}
	return out, nil
}
