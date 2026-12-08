package account

// The maturity commitment of stage 3F (design 4.2, D2): pure functions over
// the Task 3 records, no storage. Consensus arithmetic.
//
// Today the matured stake of delegated account n at p is
//
//	m_n(p) = sum over entries e of max(0, S_e - D_e(p)),
//
// D_e(p) the positive deposits of e at heights h' with 0 < h' and
// p - W < h' <= p (maturedStakeOf, inMaturityWindow; W =
// common.MinNumberOfBlocksInStake). 3F stores, per entry, its deposits (one
// item per height at which stake was added, never at height 0: genesis stake
// is matured at once) and, per delegated record, the unmaturing SCHEDULE: the
// sum over its entries of
//
//	step_e(h_j) = max(0, S_e - u_{j+1}) - max(0, S_e - u_j),   u_j = d_j + ... + d_k,
//
// so that m_n(p) = total_n - sum of the schedule at heights > p - W (the
// proof is in design 4.2). The lists change only through the stake-changing
// operations (EntryStakeChange), which first cut every item at a height <=
// h - 1 - W (N1): a stored list therefore holds at most the W+1 heights
// h-W..h of its last cut (maxMaturityItems).

import (
	"fmt"
	"math"
	"sort"

	"github.com/qwid-org/qwid-node/common"
)

// addSat adds two non-negative amounts, saturating at math.MaxInt64. Used
// only where saturation is exact or a view (ruling R21 b): EntrySteps' sums
// u_j (max(0, S - u) is the same for every u >= S, and S <= MaxInt64) and
// MaturedAt's unmatured sum (a view: floored at 0 anyway). A stored amount
// is never saturated - AddDeposit refuses an overflow.
func addSat(a, b int64) int64 {
	if s, ok := common.AddInt64Checked(a, b); ok {
		return s
	}
	return math.MaxInt64
}

// CutBelow returns the items of a height-ascending list with height >=
// h - W, i.e. without those at heights <= h - 1 - W (the maturity cut N1 of
// an operation in block h). A new slice; nil when nothing is left.
func CutBelow(items []HeightAmount, h int64) []HeightAmount {
	floor := h - common.MinNumberOfBlocksInStake
	var out []HeightAmount
	for _, it := range items {
		if it.Height >= floor {
			out = append(out, it)
		}
	}
	return out
}

// AddDeposit returns deposits with amount added at height (amounts at one
// height summed, the list kept height-ascending). A height <= 0 or an amount
// <= 0 adds nothing: genesis stake (height 0) has no deposit item (B3, ruling
// R4). A sum beyond int64 is an error (ruling R21 b; unreachable within
// MaxTotalSupply < 2^58), the input unchanged. A new slice.
func AddDeposit(deposits []HeightAmount, height, amount int64) ([]HeightAmount, error) {
	out := append([]HeightAmount(nil), deposits...)
	if height <= 0 || amount <= 0 {
		return out, nil
	}
	i := sort.Search(len(out), func(i int) bool { return out[i].Height >= height })
	if i < len(out) && out[i].Height == height {
		sum, ok := common.AddInt64Checked(out[i].Amount, amount)
		if !ok {
			return nil, fmt.Errorf("the deposit at height %d leaves int64 (%d + %d)", height, out[i].Amount, amount)
		}
		out[i].Amount = sum
		return out, nil
	}
	out = append(out, HeightAmount{})
	copy(out[i+1:], out[i:])
	out[i] = HeightAmount{Height: height, Amount: amount}
	return out, nil
}

// LockRemainder is what lock l still holds at height: today's
// StakingAccount.LockedRemainder on the record's fields (Amount - age *
// Release, 0 once the age reaches ceil(Amount / Release); everything for a
// lock made at or after height, or without a release).
func LockRemainder(l Lock, height int64) int64 {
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

// ReturnDeposit takes r back out of the deposit at initBlock (a voided
// third-party lock, today's returnDeposit): floored at 0, the item dropped
// at 0. Without an item at initBlock (never recorded, or cut) nothing
// changes - such a deposit is outside every window a reader uses. A new
// slice; nil when empty.
func ReturnDeposit(deposits []HeightAmount, initBlock, r int64) []HeightAmount {
	var out []HeightAmount
	for _, it := range deposits {
		if it.Height == initBlock && r > 0 {
			if it.Amount <= r {
				continue
			}
			it.Amount -= r
		}
		out = append(out, it)
	}
	return out
}

// EntrySteps is the unmaturing steps of one entry with stake S and its
// height-ascending deposits: step(h_j) = max(0, S - u_{j+1}) - max(0, S -
// u_j) >= 0, zero steps omitted. An entry without stake has none.
func EntrySteps(stake int64, deposits []HeightAmount) []HeightAmount {
	if stake <= 0 || len(deposits) == 0 {
		return nil
	}
	pos := func(x int64) int64 {
		if x > 0 {
			return x
		}
		return 0
	}
	out := make([]HeightAmount, 0, len(deposits))
	u := int64(0) // u_{j+1}
	for j := len(deposits) - 1; j >= 0; j-- {
		uj := addSat(u, deposits[j].Amount)
		// stake >= 0 and u, uj in [0, MaxInt64]: no difference wraps
		if step := pos(stake-u) - pos(stake-uj); step > 0 {
			out = append(out, HeightAmount{Height: deposits[j].Height, Amount: step})
		}
		u = uj
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ApplyScheduleDelta returns schedule + newSteps - oldSteps per height,
// height-ascending, items reaching 0 omitted. A negative item, a sum beyond
// int64 or more than maxMaturityItems items is an error: the schedule no
// longer equals the sum of its entries' steps (an invariant breach), never
// written.
func ApplyScheduleDelta(schedule, oldSteps, newSteps []HeightAmount) ([]HeightAmount, error) {
	sum := map[int64]int64{}
	add := func(items []HeightAmount, sign int64) error {
		for _, it := range items {
			v := it.Amount
			if sign < 0 {
				v = -v
			}
			s, ok := common.AddInt64Checked(sum[it.Height], v)
			if !ok {
				return fmt.Errorf("the schedule item at height %d leaves int64", it.Height)
			}
			sum[it.Height] = s
		}
		return nil
	}
	if err := add(schedule, 1); err != nil {
		return nil, err
	}
	if err := add(newSteps, 1); err != nil {
		return nil, err
	}
	if err := add(oldSteps, -1); err != nil {
		return nil, err
	}
	var out []HeightAmount
	for h, v := range sum {
		if v < 0 {
			return nil, fmt.Errorf("the schedule item at height %d would be %d (an entry's steps are not in its schedule)", h, v)
		}
		if v > 0 {
			out = append(out, HeightAmount{Height: h, Amount: v})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Height < out[j].Height })
	if len(out) > maxMaturityItems {
		return nil, fmt.Errorf("a schedule of %d items, at most %d", len(out), maxMaturityItems)
	}
	return out, nil
}

// MaturedAt is the matured stake at p of a delegated record with total and
// schedule: total - the schedule at heights > p - W, floored at 0. It equals
// today's maturedStakeOf for every p at or above the height the record was
// written at (design 4.2).
func MaturedAt(total int64, schedule []HeightAmount, p int64) int64 {
	floor := p - common.MinNumberOfBlocksInStake
	unmatured := int64(0)
	for _, it := range schedule {
		if it.Height > floor {
			unmatured = addSat(unmatured, it.Amount)
		}
	}
	if unmatured >= total {
		return 0
	}
	return total - unmatured
}

// EntryStakeChange is the native arithmetic of a stake-changing operation on
// entry e of delegated record d in block h (design 2.5, 4.2, 5.1; Stake,
// Unstake, StakeLockedFor, a lock void): Settle(d, e) first; the maturity
// cut N1 of e's deposits and d's schedule; deposit added at h (0: none;
// height 0 records nothing, genesis); the returned (lock height, amount)
// items of a void taken back out of their deposits; S_e := newStake; the
// delta of e's steps into d's schedule, d.Total += dS, d.Stakers += the
// change of [S_e > 0].
//
// e.Locks are the entry's locks as the operation leaves them (the caller
// removes a voided lock and adds a new one before the call). An entry whose
// stake would become 0 while one of them still holds a remainder at h
// (LockRemainder > 0) is refused (ruling R21 a; unreachable - an unstake
// cannot take locked stake, and a void returns the remainder and removes the
// lock): an unreleased lock is never dropped silently.
//
// An entry whose stake becomes 0 is left in the canonical form of an entry
// without stake (ruling R19, the value domain): no deposits, NO LOCKS, accPaid
// 0, not operational, operationalSince 0 - its rewards and its pacing memory
// (LastStakeHeight) stay. This is the one place of the rule library that
// brings an entry's stake to 0. An entry with stake gets accPaid = d.Acc.
// The caller keeps the other fields (locks of an entry with stake, the
// operational flag, LastStakeHeight) and d's StakeChangedAt.
//
// Refused, with nothing changed: a negative stake or deposit, h below a
// recorded height, an accumulator step out of range, a schedule that no
// longer covers the entry's steps, a total or stakers count out of range.
func EntryStakeChange(d *Delegated, e *StakingEntry, h, newStake, deposit int64, returned []HeightAmount) error {
	if newStake < 0 || deposit < 0 || h < 0 {
		return fmt.Errorf("stake change at %d to %d with a deposit of %d", h, newStake, deposit)
	}
	if newStake == 0 {
		for i, l := range e.Locks {
			if r := LockRemainder(l, h); r > 0 {
				return fmt.Errorf("stake change at %d to 0 under lock %d, which still holds %d", h, i, r)
			}
		}
	}
	nd, ne := *d, *e
	if err := Settle(&nd, &ne); err != nil {
		return err
	}
	oldDeposits := CutBelow(e.Deposits, h)
	schedule := CutBelow(d.Schedule, h)
	for _, list := range [][]HeightAmount{oldDeposits, schedule} {
		if n := len(list); n > 0 && list[n-1].Height > h {
			return fmt.Errorf("stake change at %d below a recorded height %d", h, list[n-1].Height)
		}
	}
	oldSteps := EntrySteps(e.Stake, oldDeposits)
	deposits, err := AddDeposit(oldDeposits, h, deposit)
	if err != nil {
		return err
	}
	for _, r := range returned {
		deposits = ReturnDeposit(deposits, r.Height, r.Amount)
	}
	if newStake == 0 || len(deposits) == 0 {
		deposits = nil
	}
	newSchedule, err := ApplyScheduleDelta(schedule, oldSteps, EntrySteps(newStake, deposits))
	if err != nil {
		return err
	}
	total, ok := common.AddInt64Checked(nd.Total-e.Stake, newStake)
	if !ok || nd.Total < e.Stake || total < 0 {
		return fmt.Errorf("the delegated total %d cannot move from a stake of %d to %d", nd.Total, e.Stake, newStake)
	}
	switch {
	case e.Stake > 0 && newStake == 0:
		if nd.Stakers == 0 {
			return fmt.Errorf("a staker leaves a delegated account that counts none")
		}
		nd.Stakers--
	case e.Stake == 0 && newStake > 0:
		if nd.Stakers == math.MaxUint32 {
			return fmt.Errorf("too many stakers")
		}
		nd.Stakers++
	}
	nd.Total, nd.Schedule = total, newSchedule
	ne.Stake, ne.Deposits = newStake, deposits
	if newStake == 0 {
		ne.Locks, ne.AccPaid, ne.Operational, ne.OperationalSince = nil, U128{}, false, 0
	} else {
		ne.AccPaid = nd.Acc
	}
	*d, *e = nd, ne
	return nil
}
