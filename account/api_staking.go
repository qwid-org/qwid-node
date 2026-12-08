package account

import (
	"fmt"

	"github.com/qwid-org/qwid-node/common"
)

// StakingPosition is the staker's position in one delegated account.
type StakingPosition struct {
	ID              int
	Entry           StakingEntry
	Accrued, Locked int64
}

// ScanStakers returns entries in ascending address order, starting after
// the supplied cursor. A zero cursor starts at the first stored address.
func ScanStakers(n int, after [20]byte, limit int) []StakingEntry {
	if n < 1 || n > 255 || limit <= 0 {
		return nil
	}
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	return generationRead(liveStaking.kv, func() []StakingEntry { return scanStakersLocked(n, after, limit) })
}

func scanStakersLocked(n int, after [20]byte, limit int) []StakingEntry {
	var entries []StakingEntry
	if liveStaking.kv != nil {
		var cursor []byte
		if after != ([20]byte{}) {
			cursor = KeyStakingEntry(n, after)
		}
		keys, values := liveStaking.page(TypeStakingEntry, []byte{byte(n)}, cursor, limit)
		for i, key := range keys {
			entries = append(entries, decoded(DecodeStakingEntry([20]byte(key[1:]), values[i])))
		}
		return entries
	}
	start := string(KeyStakingEntry(n, after))
	liveStaking.positions.from(start, func(k string) bool {
		if int(k[0]) != n {
			return false
		}
		if k == start && after != ([20]byte{}) {
			return true
		}
		entries = append(entries, liveStaking.entry(n, [20]byte([]byte(k[1:]))))
		return len(entries) < limit
	})
	return entries
}

// PositionOf reads a single position at the height of the next block.
func PositionOf(n int, staker [20]byte) StakingPosition {
	if !inView(n) {
		return StakingPosition{ID: n}
	}
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	return positionLocked(n, staker, common.GetHeight()+1)
}
func positionLocked(n int, staker [20]byte, h int64) StakingPosition {
	e := liveStaking.entry(n, staker)
	return StakingPosition{ID: n, Entry: e, Accrued: Accrued(liveStaking.delegated[n], e), Locked: e.LockedTotal(h)}
}

// StakingOf reads every position at one height under the staking read lock.
func StakingOf(staker [20]byte) []StakingPosition {
	h := common.GetHeight() + 1
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	return generationRead(liveStaking.kv, func() []StakingPosition {
		var out []StakingPosition
		for n := 1; n < len(liveStaking.delegated); n++ {
			if p := positionLocked(n, staker, h); !entryIsDefault(p.Entry) {
				out = append(out, p)
			}
		}
		return out
	})
}

// DistributeReward adds minted coin to the delegated accumulator.
func DistributeReward(n int, amount, height int64) error {
	if !inView(n) {
		return fmt.Errorf("invalid delegated account %d", n)
	}
	if amount == 0 {
		return nil
	}
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	d := liveStaking.delegated[n]
	if err := d.Distribute(amount); err != nil {
		return err
	}
	if err := addStakingSupply(0, amount); err != nil {
		return err
	}
	liveStaking.putDelegated(n, d)
	return nil
}

// CreditReward adds a direct payment, including to a zero-stake operator.
func CreditReward(n int, staker [20]byte, amount, height int64) error {
	if !inView(n) {
		return fmt.Errorf("invalid delegated account %d", n)
	}
	if amount == 0 {
		return nil
	}
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	e := liveStaking.entry(n, staker)
	if err := Credit(&e, amount); err != nil {
		return err
	}
	if err := addStakingSupply(0, amount); err != nil {
		return err
	}
	liveStaking.putEntry(n, e)
	return nil
}

func Withdrawable(n int, staker [20]byte) int64 {
	if !inView(n) {
		return 0
	}
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	return EntryWithdrawable(liveStaking.delegated[n], liveStaking.entry(n, staker))
}

// WithdrawReward settles the position and transfers the amount to the liquid
// balance under both family locks. A refused operation leaves both intact.
func WithdrawReward(staker [20]byte, n int, amount, height int64) error {
	if !inView(n) || amount >= 0 {
		return fmt.Errorf("invalid reward withdrawal from delegated account %d", n)
	}
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	d, e := liveStaking.delegated[n], liveStaking.entry(n, staker)
	if err := WithdrawSettled(&d, &e, -amount); err != nil {
		return err
	}
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	s := nativeAccounts.supplyTotals()
	if s.Rewards < -amount {
		return fmt.Errorf("withdrawal exceeds recorded rewards")
	}
	a, _ := nativeAccounts.account(staker)
	balance, ok := common.AddInt64Checked(a.Balance, -amount)
	if !ok {
		return fmt.Errorf("reward withdrawal overflows liquid balance")
	}
	a.Balance = balance
	if err := nativeAccounts.store(a); err != nil {
		return err
	}
	s = nativeAccounts.supplyTotals()
	s.Rewards += amount
	nativeAccounts.put(TypeSupplyTotals, "", EncodeSupplyTotals(s))
	liveStaking.putDelegated(n, d)
	liveStaking.putEntry(n, e)
	appendStakingEventLocked(staker, StakingEvent{Kind: EventRewardWithdrawal, ID: uint8(n), Height: height, Amount: -amount})
	return nil
}

// SetGenesisStake installs the allocation at height zero. The height-zero
// detail records the initial principal, which is already mature for block one.
func SetGenesisStake(staker [20]byte, n int, amount, locked, release, blockTime int64, operational bool) error {
	if n < 1 || n > 255 || amount < 0 || locked < 0 || locked > amount || release < 0 {
		return fmt.Errorf("invalid genesis stake in delegated account %d", n)
	}
	if err := LockScheduleRefusal(locked, release); err != nil {
		return err
	}
	sa := StakingAccount{
		Address: staker, DelegatedAccount: common.GetDelegatedAccountAddress(int16(n)).ByteValue,
		StakedBalance: amount, OperationalAccount: operational, OperationalSince: blockTime,
	}
	if locked > 0 {
		sa.LockedAmount = []int64{locked}
		sa.ReleasePerBlock = []int64{release}
		sa.LockedInitBlock = []int64{0}
		sa.LockSender = []common.Address{{ByteValue: staker}}
		sa.LockSlots = []byte{0}
	}
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	defer BumpStakingGeneration()
	return writeStake(n, sa, 0, blockTime, 0, nil)
}

// DelegatedAccounts snapshots the validator aggregates for a single RPC reply.
func DelegatedAccounts() [256]Delegated {
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	var records [256]Delegated
	for i := range records {
		records[i] = delegatedLocked(i)
	}
	return records
}
