package account

import (
	"bytes"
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
	StakingRWMutex.RLock()
	defer StakingRWMutex.RUnlock()
	records := StakingAccounts[n].AllStakingAccounts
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
	StakingRWMutex.RLock()
	defer StakingRWMutex.RUnlock()
	var out []StakingPosition
	for n := 1; n < len(StakingAccounts); n++ {
		if sa, ok := StakingAccounts[n].AllStakingAccounts[staker]; ok {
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
