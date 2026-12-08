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
	records := stakingState[n].AllStakingAccounts
	var keys [][20]byte
	for k := range records {
		if after == ([20]byte{}) || bytes.Compare(k[:], after[:]) > 0 {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool { return bytes.Compare(keys[i][:], keys[j][:]) < 0 })
	var out []StakingEntry
	for _, k := range keys[:min(limit, len(keys))] {
		e := entryFromOld(records[k])
		e.Staker = k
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
	for n := 1; n < len(stakingState); n++ {
		if sa, ok := stakingState[n].AllStakingAccounts[staker]; ok {
			e := entryFromOld(sa)
			e.Staker = staker
			out = append(out, StakingPosition{ID: n, Entry: e, Locked: e.LockedTotal(h)})
		}
	}
	return out
}

// RewardStakerTransitional applies an individual payout until the reward
// accumulator replaces per-staker writes.
func RewardStakerTransitional(staker []byte, amount, height int64, n int) error {
	return rewardStaker(staker, amount, height, n)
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
		StakingDetails: map[int64][]StakingDetail{0: {{Amount: amount, LastUpdated: blockTime}}},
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
	record := &stakingState[n]
	if record.AllStakingAccounts == nil {
		record.AllStakingAccounts = make(map[[20]byte]StakingAccount)
	}
	record.AllStakingAccounts[staker] = sa
	record.StakeChangedAt = blockTime
	BumpStakingGeneration()
	return nil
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
	payload := func(sa StakingAccount) []byte {
		return append(sa.Marshal(), common.GetByteInt64(sa.lockedTotal(height))...)
	}
	if n >= 0 && n < len(stakingState) {
		return payload(stakingState[n].AllStakingAccounts[staker])
	}
	if n != -1 {
		return nil
	}
	var entries []byte
	var count int32
	for i := 1; i < len(stakingState); i++ {
		sa := stakingState[i].AllStakingAccounts[staker]
		if sa.StakedBalance > 0 || sa.StakingRewards > 0 {
			entries = append(entries, common.BytesToLenAndBytes(payload(sa))...)
			count++
		}
	}
	return append(common.GetByteInt32(count), entries...)
}
