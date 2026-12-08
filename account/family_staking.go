package account

import (
	"fmt"
	"slices"
	"sync/atomic"

	"github.com/qwid-org/qwid-node/common"
)

// stakingFamily keeps the canonical entry bytes and a decoded copy of each
// delegated record. The copy lets a view read every schedule without decoding
// entries or retaining any caller-owned slices.
type stakingFamily struct {
	rows      familyRecords
	delegated [256]Delegated
}

func (f *stakingFamily) putDelegated(n int, d Delegated) {
	key := string(KeyDelegated(n))
	b := EncodeDelegated(d)
	if f.rows == nil {
		f.rows = familyRecords{}
	}
	if f.rows.put(TypeDelegated, key, b) {
		d.Schedule = slices.Clone(d.Schedule)
		f.delegated[n] = d
	}
}

func (f *stakingFamily) putEntry(n int, e StakingEntry) {
	if f.rows == nil {
		f.rows = familyRecords{}
	}
	f.rows.put(TypeStakingEntry, string(KeyStakingEntry(n, e.Staker)), EncodeStakingEntry(e))
}

var stakingEntryReads, nativeRecordScans atomic.Uint64

func EntryReadsForTest() uint64 { return stakingEntryReads.Load() }
func ScansForTest() uint64      { return nativeRecordScans.Load() }

func (f *stakingFamily) entry(n int, addr [20]byte) StakingEntry {
	stakingEntryReads.Add(1)
	b := f.rows[TypeStakingEntry][string(KeyStakingEntry(n, addr))]
	if b == nil {
		return StakingEntry{Staker: addr}
	}
	return decoded(DecodeStakingEntry(addr, b))
}

func decodeStakingFamily(b []byte) (*stakingFamily, error) {
	f := new(stakingFamily)
	rows, err := decodeFamilySnapshot(b, func(typ byte, key, val []byte) error {
		if len(key) == 0 || key[0] == 0 {
			return fmt.Errorf("missing delegated account id")
		}
		switch typ {
		case TypeDelegated:
			if len(key) == 1 {
				d, err := DecodeDelegated(val)
				f.delegated[key[0]] = d
				return err
			}
		case TypeStakingEntry:
			if len(key) == 21 {
				_, err := DecodeStakingEntry([20]byte(key[1:]), val)
				return err
			}
		}
		return fmt.Errorf("invalid staking record type %02x or key length %d", typ, len(key))
	})
	if err != nil {
		return nil, err
	}
	f.rows = rows
	return f, nil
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

func (f *stakingFamily) accountGroups() *[256]StakingAccountsType {
	var groups [256]StakingAccountsType
	for n, d := range f.delegated {
		groups[n] = StakingAccountsType{AllStakingAccounts: make(map[[20]byte]StakingAccount), StakeChangedAt: d.StakeChangedAt, Operator: d.Operator, PendingOperator: d.PendingOperator, PendingSince: d.PendingSince, RandCommit: d.RandCommit, RandCommitHeight: d.RandCommitHeight}
	}
	for key, b := range f.rows[TypeStakingEntry] {
		n := int(key[0])
		addr := [20]byte([]byte(key[1:]))
		groups[n].AllStakingAccounts[addr] = stakingAccountFromEntry(n, decoded(DecodeStakingEntry(addr, b)))
	}
	return &groups
}

func stakingFamilyFromGroups(groups *[256]StakingAccountsType) (*stakingFamily, error) {
	f := new(stakingFamily)
	for n := 1; n < len(groups); n++ {
		t := &groups[n]
		d := Delegated{StakeChangedAt: t.StakeChangedAt, Operator: t.Operator, PendingOperator: t.PendingOperator, PendingSince: t.PendingSince, RandCommit: t.RandCommit, RandCommitHeight: t.RandCommitHeight}
		var lastChange int64
		for addr, sa := range t.AllStakingAccounts {
			e := entryFromOld(sa)
			e.Staker = addr
			if e.Stake == 0 {
				e.Deposits = nil
			}
			if err := entryRefusal(e); err != nil {
				return nil, fmt.Errorf("staking entry %d/%x: %w", n, addr, err)
			}
			f.putEntry(n, e)
			if e.Stake > 0 {
				d.Stakers++
			}
			total, ok := common.AddInt64Checked(d.Total, e.Stake)
			if !ok {
				return nil, fmt.Errorf("staking total overflow for %d", n)
			}
			d.Total = total
			lastChange = max(lastChange, e.LastStakeHeight)
			if l := len(e.Deposits); l > 0 {
				lastChange = max(lastChange, e.Deposits[l-1].Height)
			}
		}
		for addr := range t.AllStakingAccounts {
			e := f.entry(n, addr)
			var err error
			d.Schedule, err = ApplyScheduleDelta(d.Schedule, nil, EntrySteps(e.Stake, CutBelow(e.Deposits, lastChange)))
			if err != nil {
				return nil, err
			}
		}
		if err := delegatedRefusal(d); err != nil {
			return nil, err
		}
		f.putDelegated(n, d)
	}
	return f, nil
}

var liveStaking stakingFamily

// syncDelegatedMetadata writes fields changed by an operator or RANDAO step.
// Maturity and totals only change on position writes.
func syncDelegatedMetadata(n int) {
	t := &stakingState[n]
	d := liveStaking.delegated[n]
	d.Operator, d.PendingOperator, d.PendingSince = t.Operator, t.PendingOperator, t.PendingSince
	d.RandCommit, d.RandCommitHeight = t.RandCommit, t.RandCommitHeight
	d.StakeChangedAt = t.StakeChangedAt
	liveStaking.putDelegated(n, d)
}

// writeStake applies one position transition under the staking write lock.
func writeStake(n int, sa StakingAccount, h, blockTime, deposit int64, returns []HeightAmount) error {
	d := liveStaking.delegated[n]
	e := liveStaking.entry(n, sa.Address)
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
	if err := addStakingSupply(d.Total-liveStaking.delegated[n].Total, 0); err != nil {
		return err
	}
	liveStaking.putEntry(n, e)
	liveStaking.putDelegated(n, d)
	t := &stakingState[n]
	if t.AllStakingAccounts == nil {
		t.AllStakingAccounts = make(map[[20]byte]StakingAccount)
	}
	if entryIsDefault(e) {
		delete(t.AllStakingAccounts, e.Staker)
	} else {
		t.AllStakingAccounts[e.Staker] = stakingAccountFromEntry(n, e)
	}
	t.StakeChangedAt = blockTime
	return nil
}

// WalkStakingRoot visits the committed staking records in type and key order.
func WalkStakingRoot(count func(int), visit func(byte, string, []byte)) {
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	f := &liveStaking
	count(len(f.rows[TypeStakingEntry]) + len(f.rows[TypeDelegated]))
	f.rows.ordered(visit)
}

func (f *stakingFamily) recount() (staked, rewards int64) {
	nativeRecordScans.Add(1)
	for key, b := range f.rows[TypeStakingEntry] {
		e := decoded(DecodeStakingEntry([20]byte([]byte(key[1:])), b))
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
