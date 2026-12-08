package account

import (
	"fmt"
	"slices"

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

func (f *stakingFamily) entry(n int, addr [20]byte) StakingEntry {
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
	for _, d := range e.Deposits {
		if d.Amount <= 0 || d.Height <= 0 {
			panic("invalid staking deposit")
		}
		if sa.StakingDetails == nil {
			sa.StakingDetails = map[int64][]StakingDetail{}
		}
		sa.StakingDetails[d.Height] = append(sa.StakingDetails[d.Height], StakingDetail{Amount: d.Amount})
	}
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

// WalkStakingRoot visits the committed staking records in type and key order.
func WalkStakingRoot(count func(int), visit func(byte, string, []byte)) {
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	f := decoded(stakingFamilyFromGroups(&stakingState))
	count(len(f.rows[TypeStakingEntry]) + len(f.rows[TypeDelegated]))
	f.rows.ordered(visit)
}
