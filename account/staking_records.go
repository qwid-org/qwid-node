package account

import (
	"slices"
	"sync/atomic"

	"github.com/qwid-org/qwid-node/common"
)

// stakingFamily keeps the canonical entry bytes and a decoded copy of each
// delegated record. The copy lets a view read every schedule without decoding
// entries or retaining any caller-owned slices.
type stakingFamily struct {
	recordStore
	candidates, young, pacing, expiry orderedIndex
	youngStart                        int64
	delegatedWrites, entryWrites      uint64

	delegated [256]Delegated
}

func (f *stakingFamily) putDelegated(n int, d Delegated) {
	key := string(KeyDelegated(n))
	b := EncodeDelegated(d)
	if f.write(TypeDelegated, key, b) {
		f.delegatedWrites++
		d.Schedule = slices.Clone(d.Schedule)
		f.delegated[n] = d
	}
}

func (f *stakingFamily) putEntry(n int, e StakingEntry) {
	key := string(KeyStakingEntry(n, e.Staker))
	value := EncodeStakingEntry(e)
	previous := f.read(TypeStakingEntry, key)
	if !f.write(TypeStakingEntry, key, value) {
		return
	}
	if previous != nil {
		f.indexEntry(n, decoded(DecodeStakingEntry(e.Staker, previous)), false)
	}
	f.indexEntry(n, e, true)
	f.entryWrites++

}

var stakingEntryReads, nativeRecordScans atomic.Uint64

func EntryReadsForTest() uint64 { return stakingEntryReads.Load() }
func ScansForTest() uint64      { return nativeRecordScans.Load() }

func (f *stakingFamily) entry(n int, addr [common.AddressLength]byte) StakingEntry {
	stakingEntryReads.Add(1)
	b := f.read(TypeStakingEntry, string(KeyStakingEntry(n, addr)))
	if b == nil {
		return StakingEntry{Staker: addr}
	}
	return decoded(DecodeStakingEntry(addr, b))
}

func stakingAccountFromEntry(n int, e StakingEntry) StakingAccount {
	sa := StakingAccount{
		StakedBalance:      e.Stake,
		StakingRewards:     e.Rewards,
		Address:            e.Staker,
		OperationalAccount: e.Operational,
		OperationalSince:   e.OperationalSince,
		LastStakeHeight:    e.LastStakeHeight,
	}
	da := common.GetDelegatedAccountAddress(int16(n))
	copy(sa.DelegatedAccount[:], da.GetBytes())
	for _, l := range e.Locks {
		sa.LockedAmount = append(sa.LockedAmount, l.Amount)
		sa.ReleasePerBlock = append(sa.ReleasePerBlock, l.Release)
		sa.LockedInitBlock = append(sa.LockedInitBlock, l.InitBlock)
		sa.LockSender = append(sa.LockSender, common.Address{ByteValue: l.Sender})
		sa.LockSlots = append(sa.LockSlots, l.Slots)
	}
	sa.deposits = slices.Clone(e.Deposits)
	return sa
}

func (f *stakingFamily) position(n int, addr [common.AddressLength]byte) (StakingAccount, bool) {
	if !inView(n) {
		return StakingAccount{}, false
	}
	e := f.entry(n, addr)
	if entryIsDefault(e) {
		return StakingAccount{}, false
	}
	return stakingAccountFromEntry(n, e), true
}

// The candidate search still examines each position in one delegated account.
var liveStaking stakingFamily

// writeStake applies one position transition under the staking write lock.
func writeStake(n int, sa StakingAccount, h, blockTime, deposit int64, returns []HeightAmount) error {
	d := liveStaking.delegated[n]
	if err := writeStakeEntry(n, sa, h, blockTime, deposit, returns, &d); err != nil {
		return err
	}
	liveStaking.putDelegated(n, d)
	return nil
}

// writeStakeEntry accumulates changes into one delegated record while the caller
// holds the staking write lock. VoidLocks publishes that record after the group.
func writeStakeEntry(n int, sa StakingAccount, h, blockTime, deposit int64, returns []HeightAmount, aggregate *Delegated) error {
	d := *aggregate
	e := liveStaking.entry(n, sa.Address)
	oldStake := e.Stake
	fields := entryFromOld(sa)
	e.Locks, e.LastStakeHeight, e.Operational, e.OperationalSince = fields.Locks, fields.LastStakeHeight, fields.Operational, fields.OperationalSince
	if err := EntryStakeChange(&d, &e, h, sa.StakedBalance, deposit, returns); err != nil {
		return err
	}
	d.StakeChangedAt = blockTime
	if err := entryRefusal(e); err != nil {
		return err
	}
	if err := delegatedRefusal(d); err != nil {
		return err
	}
	if err := addStakingSupply(d.Total-aggregate.Total, 0); err != nil {
		return err
	}
	if h > 0 {
		markOperatorTouched(n, sa.Address, oldStake)
	}
	liveStaking.putEntry(n, e)
	*aggregate = d
	return nil
}

// WalkStakingRoot visits the committed staking records in type and key order.

func (f *stakingFamily) recount() (staked, rewards int64) {
	for _, d := range f.delegated {
		rewards += d.Unsettled
	}
	nativeRecordScans.Add(1)
	for key, b := range f.records(TypeStakingEntry, nil) {
		e := decoded(DecodeStakingEntry([common.AddressLength]byte([]byte(key[1:])), b))
		var ok bool
		if staked, ok = common.AddInt64Checked(staked, e.Stake); !ok {
			panic("staking recount overflow")
		}
		if rewards, ok = common.AddInt64Checked(rewards, e.Rewards); !ok {
			panic("reward recount overflow")
		}
	}
	return
}
