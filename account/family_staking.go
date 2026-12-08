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
	recordStore
	positions, candidates, young, pacing orderedIndex
	youngStart                           int64
	delegatedWrites, entryWrites         uint64
	rows                                 familyRecords
	stakers                              [256]map[[20]byte]struct{}
	delegated                            [256]Delegated
}

func (f *stakingFamily) putDelegated(n int, d Delegated) {
	key := string(KeyDelegated(n))
	b := EncodeDelegated(d)
	if f.write(&f.rows, TypeDelegated, key, b) {
		f.delegatedWrites++
		d.Schedule = slices.Clone(d.Schedule)
		f.delegated[n] = d
	}
}

func (f *stakingFamily) putEntry(n int, e StakingEntry) {
	key := string(KeyStakingEntry(n, e.Staker))
	value := EncodeStakingEntry(e)
	previous := f.read(f.rows, TypeStakingEntry, key)
	if !f.write(&f.rows, TypeStakingEntry, key, value) {
		return
	}
	if previous != nil {
		f.indexEntry(n, decoded(DecodeStakingEntry(e.Staker, previous)), false)
	}
	f.indexEntry(n, e, true)
	f.entryWrites++
	if f.kv != nil {
		return
	}
	if (previous == nil) != (value == nil) {
		f.positions.set([]byte(key), value != nil)
	}
	if value == nil {
		delete(f.stakers[n], e.Staker)
		return
	}
	if f.stakers[n] == nil {
		f.stakers[n] = make(map[[20]byte]struct{})
	}
	f.stakers[n][e.Staker] = struct{}{}
}

var stakingEntryReads, nativeRecordScans atomic.Uint64

func EntryReadsForTest() uint64 { return stakingEntryReads.Load() }
func ScansForTest() uint64      { return nativeRecordScans.Load() }

func (f *stakingFamily) entry(n int, addr [20]byte) StakingEntry {
	stakingEntryReads.Add(1)
	b := f.read(f.rows, TypeStakingEntry, string(KeyStakingEntry(n, addr)))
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
				addr := [20]byte(key[1:])
				id := key[0]
				if f.stakers[id] == nil {
					f.stakers[id] = make(map[[20]byte]struct{})
				}
				f.stakers[id][addr] = struct{}{}
				f.positions.set(key, true)
				e, err := DecodeStakingEntry(addr, val)
				if err == nil {
					f.indexEntry(int(id), e, true)
				}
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

func (f *stakingFamily) position(n int, addr [20]byte) (StakingAccount, bool) {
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
func (f *stakingFamily) group(n int) StakingAccountsType {
	d := f.delegated[n]
	g := StakingAccountsType{AllStakingAccounts: make(map[[20]byte]StakingAccount, len(f.stakers[n])), StakeChangedAt: d.StakeChangedAt, Operator: d.Operator, PendingOperator: d.PendingOperator, PendingSince: d.PendingSince, RandCommit: d.RandCommit, RandCommitHeight: d.RandCommitHeight}
	for key, b := range f.records(f.rows, TypeStakingEntry, []byte{byte(n)}) {
		addr := [20]byte([]byte(key[1:]))
		g.AllStakingAccounts[addr] = stakingAccountFromEntry(n, decoded(DecodeStakingEntry(addr, b)))
	}
	return g
}

var liveStaking stakingFamily

// writeStake applies one position transition under the staking write lock.
func writeStake(n int, sa StakingAccount, h, blockTime, deposit int64, returns []HeightAmount) error {
	d := liveStaking.delegated[n]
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
	if err := addStakingSupply(d.Total-liveStaking.delegated[n].Total, 0); err != nil {
		return err
	}
	if h > 0 {
		markOperatorTouched(n, sa.Address, oldStake)
	}
	liveStaking.putEntry(n, e)
	liveStaking.putDelegated(n, d)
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
	for _, d := range f.delegated {
		rewards += d.Unsettled
	}
	nativeRecordScans.Add(1)
	for key, b := range f.records(f.rows, TypeStakingEntry, nil) {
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
