package account

import (
	"bytes"
	"fmt"
	"sort"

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
	records := liveStaking.stakers[n]
	var keys [][20]byte
	for k := range records {
		if after == ([20]byte{}) || bytes.Compare(k[:], after[:]) > 0 {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool { return bytes.Compare(keys[i][:], keys[j][:]) < 0 })
	var out []StakingEntry
	for _, k := range keys[:min(limit, len(keys))] {
		e := liveStaking.entry(n, k)
		out = append(out, e)
	}
	return out
}

// StakingOf reads every position at one height under the staking read lock.
func StakingOf(staker [20]byte) []StakingPosition {
	h := common.GetHeight() + 1
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	var out []StakingPosition
	for n := 1; n < len(liveStaking.delegated); n++ {
		if e := liveStaking.entry(n, staker); !entryIsDefault(e) {
			out = append(out, StakingPosition{ID: n, Entry: e, Accrued: Accrued(liveStaking.delegated[n], e), Locked: e.LockedTotal(h)})
		}
	}
	return out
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

// LegacyStakingReply produces the STAK or ACCS payload until the staking RPC
// format changes. A negative id selects all entries with stake or rewards.
func LegacyStakingReply(staker [20]byte, n int, height int64) []byte {
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	payload := func(id int, e StakingEntry) []byte {
		sa := stakingAccountFromEntry(id, e)
		sa.StakingRewards = EntryWithdrawable(liveStaking.delegated[id], e)
		return append(sa.Marshal(), common.GetByteInt64(e.LockedTotal(height))...)
	}
	if n == 0 {
		sa := StakingAccount{}
		return append(sa.Marshal(), common.GetByteInt64(0)...)
	}
	if inView(n) {
		return payload(n, liveStaking.entry(n, staker))
	}
	if n != -1 {
		return nil
	}
	var entries []byte
	var count int32
	for i := 1; i < len(liveStaking.delegated); i++ {
		e := liveStaking.entry(i, staker)
		if e.Stake > 0 || e.Rewards > 0 {
			entries = append(entries, common.BytesToLenAndBytes(payload(i, e))...)
			count++
		}
	}
	return append(common.GetByteInt32(count), entries...)
}
