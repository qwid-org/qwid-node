package account

import (
	"encoding/binary"
	"math"
	"slices"

	"github.com/qwid-org/qwid-node/common"
)

// orderedIndex holds the native index keys in canonical byte order.
type orderedIndex struct {
	recordStore
	typ byte
}

func (i *orderedIndex) set(key []byte, present bool) {

	var v []byte
	if present {
		v = IndexValue()
	}
	i.write(i.typ, string(key), v)
	return
}

func (i *orderedIndex) from(start string, visit func(string) bool) {

	// Range starts are prefixes shorter than the physical index keys.
	cursor := []byte(start)
	for {
		keys, _ := i.page(i.typ, nil, cursor, 64)
		for _, key := range keys {
			if !visit(string(key)) {
				return
			}
		}
		if len(keys) < 64 {
			return
		}
		cursor = keys[len(keys)-1]
	}
}

func (f *stakingFamily) indexEntry(n int, e StakingEntry, present bool) {
	if due, ok := earliestLockExpiry(e); ok {
		f.expiry.set(KeyYoungLock(due, n, e.Staker), present)
	}
	if e.Operational {
		f.candidates.set(KeyOperatorCandidate(n, e.Stake, e.OperationalSince, e.Staker), present)
	}
	if e.Stake == 0 && e.Rewards == 0 && len(e.Locks) == 0 && e.LastStakeHeight > 0 {
		f.pacing.set(KeyPacingExpiry(e.LastStakeHeight, n, e.Staker), present)
	}
	for _, l := range e.Locks {
		if l.Slots != 0 && (!present || l.InitBlock >= f.youngStart) {
			f.young.set(KeyYoungLock(l.InitBlock, n, e.Staker), present)
		}
	}
}

// expiredKeys copies keys before mutation. The zero limit requests the whole prefix.
func (i *orderedIndex) expiredKeys(last int64, limit int) []string {
	if last < 0 {
		return nil
	}
	var keys []string
	i.from("", func(k string) bool {
		if binary.BigEndian.Uint64([]byte(k[:8])) > uint64(last) {
			return false
		}
		keys = append(keys, k)
		return limit == 0 || len(keys) < limit
	})
	return keys
}

func ExpirePacing(height int64) {
	AssertWriterRole()
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	for _, k := range liveStaking.pacing.expiredKeys(height-common.MinNumberOfBlocksInStake, 0) {
		n := int(k[8])
		e := liveStaking.entry(n, [common.AddressLength]byte([]byte(k[9:])))
		e.LastStakeHeight = 0
		liveStaking.putEntry(n, e)
	}
}

func CleanYoungLockIndex(height int64) int {
	AssertWriterRole()
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	last := height - common.RecoveryCommitMaturityBlocks
	keys := liveStaking.young.expiredKeys(last, 64)
	for _, k := range keys {
		liveStaking.young.set([]byte(k), false)
	}
	if last >= 0 {
		liveStaking.youngStart = max(liveStaking.youngStart, last+1)
	}
	return len(keys)
}

func (f *stakingFamily) youngPositions(height int64) [256]map[[common.AddressLength]byte]struct{} {
	var result [256]map[[common.AddressLength]byte]struct{}
	start := binary.BigEndian.AppendUint64(nil, uint64(max(0, height-common.RecoveryCommitMaturityBlocks+1)))
	f.young.from(string(start), func(k string) bool {
		if binary.BigEndian.Uint64([]byte(k[:8])) > uint64(height) {
			return false
		}
		n := k[8]
		if result[n] == nil {
			result[n] = map[[common.AddressLength]byte]struct{}{}
		}
		result[n][[common.AddressLength]byte([]byte(k[9:]))] = struct{}{}
		return true
	})
	return result
}

// Each position has one release cursor, even when many locks expire together.
func earliestLockExpiry(e StakingEntry) (int64, bool) {
	var first int64
	for _, l := range e.Locks {
		if l.Release <= 0 || l.Amount <= 0 {
			continue
		}
		duration := 1 + (l.Amount-1)/l.Release
		if l.InitBlock > math.MaxInt64-duration {
			continue
		}
		due := l.InitBlock + duration
		if first == 0 || due < first {
			first = due
		}
	}
	return first, first != 0
}

// Expired locks have no voting or withdrawal weight at their release height.
// Bound physical reclamation during a synchronized expiry over many positions.
func CleanReleasedLocks(height int64) {
	AssertWriterRole()
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	for _, k := range liveStaking.expiry.expiredKeys(height, common.LockExpiryCleanupPerBlock) {
		n := int(k[8])
		e := liveStaking.entry(n, [common.AddressLength]byte([]byte(k[9:])))
		e.Locks = slices.DeleteFunc(e.Locks, func(l Lock) bool {
			return l.Release > 0 && l.Amount > 0 && height >= l.InitBlock && height-l.InitBlock > (l.Amount-1)/l.Release
		})
		liveStaking.putEntry(n, e)
	}
}
