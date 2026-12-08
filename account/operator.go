package account

import (
	"bytes"

	"github.com/qwid-org/qwid-node/common"
)

// The operator of a delegated account is stored state (stage 2C, GOV-02,
// spec section 1): StakingAccountsType.Operator, with a recorded change
// (PendingOperator, PendingSince) that takes effect
// common.OperatorChangeDelayBlocks after it was recorded. The zero address is
// "no operator" everywhere: no producer, no attester, no proof signer.

// operatorTouched marks the delegated accounts whose stake an operation of
// the block being applied changed - a stake, an unstake or a lock (own or
// third-party). Only these are recorded at the end of the block
// (RecordTouchedOperatorCandidates): between triggers the stored values
// stand, so every node and every snapshot agree. Guarded by stakingRWMutex.
var operatorTouched [256]bool

// stakersBefore[n] is, for an account marked in the block being applied, the
// set of addresses that held stake in it before the block's first change to
// it - the parent's stakers. "The account holds no stake but the candidate's
// own" is judged on it (recordOperatorCandidate), so stake someone else puts
// in during the same block - a front-run of the candidate's first stake -
// cannot turn a fresh account's first operator into a day's wait. Guarded by
// stakingRWMutex.
var stakersBefore [256]map[[common.AddressLength]byte]bool

// markOperatorTouched marks n. The caller holds stakingRWMutex for writing
// and calls it BEFORE writing its change to n's entries, and only once the
// change can no longer fail: the first mark of n in a block takes the
// parent's stakers from the entries as they still are.
func markOperatorTouched(n int) {
	if n <= 0 || n >= len(operatorTouched) {
		return
	}
	if !operatorTouched[n] {
		before := map[[common.AddressLength]byte]bool{}
		for address := range liveStaking.stakers[n] {
			if liveStaking.entry(n, address).Stake != 0 {
				before[address] = true
			}
		}
		stakersBefore[n] = before
	}
	operatorTouched[n] = true
}

// ResetOperatorTriggers forgets the accounts marked so far. Block application
// calls it before the block's first transaction, so a block that failed
// half-way leaves no mark behind.
func ResetOperatorTriggers() {
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	defer BumpStakingGeneration()
	operatorTouched = [256]bool{}
	stakersBefore = [256]map[[common.AddressLength]byte]bool{}
}

// RecordTouchedOperatorCandidates records the candidate of every delegated
// account the block at height touched (RecordOperatorCandidate) and clears
// the marks.
func RecordTouchedOperatorCandidates(height int64) {
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	defer BumpStakingGeneration()
	for n := 1; n < len(operatorTouched); n++ {
		if operatorTouched[n] {
			recordLiveOperatorCandidate(n, height, stakersBefore[n])
		}
	}
	operatorTouched = [256]bool{}
	stakersBefore = [256]map[[common.AddressLength]byte]bool{}
}

// RecordOperatorCandidate records, at the end of the block at height, the
// candidate of delegated account n against its stored operator (spec section
// 1, "Recording"):
//   - candidate == Operator: a pending change is cleared;
//   - height 0 (genesis), or Operator is none and the account held no stake
//     but the candidate's own entry before the block (a new or abandoned
//     account: nobody to protect; a third-party lock into the candidate's
//     entry is that entry's stake): the candidate becomes the operator at
//     once, nothing pending;
//   - otherwise, a candidate other than the pending one (or no change
//     pending) becomes PendingOperator, with PendingSince = height - unless
//     a change is already pending and the current operator is none or holds
//     no operational stake, in which case the clock keeps running (nobody
//     whom the delay protects is operating).
//
// No candidate at all is a pending change to none. An account with other
// stakers' stake and no operator thus waits OperatorChangeDelayBlocks for its
// first operator too: ProducerStakeMatured judges the account's stake, so an
// operator taking it at once would command the delegators' matured stake -
// reward share, proofs, vote weight - from the next block.
func RecordOperatorCandidate(n int, height int64) {
	if n <= 0 || n >= len(liveStaking.delegated) {
		return
	}
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	defer BumpStakingGeneration()
	recordLiveOperatorCandidate(n, height, nil)
}

func recordLiveOperatorCandidate(n int, height int64, before map[[20]byte]bool) {
	g := liveStaking.group(n)
	recordOperatorCandidate(&g, height, before)
	d := liveStaking.delegated[n]
	d.Operator, d.PendingOperator, d.PendingSince = g.Operator, g.PendingOperator, g.PendingSince
	liveStaking.putDelegated(n, d)
}

// recordOperatorCandidate: before is the account's stakers before the block
// (stakersBefore); nil when the block did not change its stake, so the
// current entries are the parent's.
func recordOperatorCandidate(t *StakingAccountsType, height int64, before map[[common.AddressLength]byte]bool) {
	candidate, _ := operatorCandidateOf(t, height)
	var none [common.AddressLength]byte
	switch {
	case candidate == t.Operator:
		t.PendingOperator, t.PendingSince = none, 0
	case height == 0 || (t.Operator == none && onlyStakeIsOwn(t, before, candidate)):
		t.Operator = candidate
		t.PendingOperator, t.PendingSince = none, 0
	case !t.hasPendingOperator():
		t.PendingOperator, t.PendingSince = candidate, height
	case candidate != t.PendingOperator:
		t.PendingOperator = candidate
		if t.Operator != none && holdsOperationalStake(t, t.Operator, height) {
			t.PendingSince = height
		}
	}
}

// onlyStakeIsOwn: no address but candidate held stake in t before the block
// (before, the parent's stakers; nil: t's entries are the parent's).
func onlyStakeIsOwn(t *StakingAccountsType, before map[[common.AddressLength]byte]bool, candidate [common.AddressLength]byte) bool {
	if before != nil {
		for address := range before {
			if address != candidate {
				return false
			}
		}
		return true
	}
	for address, staking := range t.AllStakingAccounts {
		if address != candidate && staking.StakedBalance != 0 {
			return false
		}
	}
	return true
}

// hasPendingOperator: a change is recorded. A change is never recorded at
// height 0 (genesis is immediate), so PendingSince 0 means none.
func (t *StakingAccountsType) hasPendingOperator() bool {
	return t.PendingSince > 0
}

// PromoteDueOperators runs at the end of the block at height, after
// RecordTouchedOperatorCandidates: every change recorded at PendingSince with
// PendingSince + OperatorChangeDelayBlocks - 1 <= height becomes the
// operator, so the state the next block is judged against already names it.
// It returns the delegated accounts promoted (stage 2C hook: Task 4 clears
// their RANDAO commitment here).
func PromoteDueOperators(height int64) []int {
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	defer BumpStakingGeneration()
	var promoted []int
	var none [common.AddressLength]byte
	for n := 1; n < len(liveStaking.delegated); n++ {
		t := liveStaking.delegated[n]
		if t.PendingSince == 0 || t.PendingSince+common.OperatorChangeDelayBlocks-1 > height {
			continue
		}
		t.Operator = t.PendingOperator
		t.PendingOperator, t.PendingSince = none, 0
		liveStaking.putDelegated(n, t)
		promoted = append(promoted, n)
	}
	return promoted
}

// RestartPendingOperatorChanges sets the clock of every pending operator
// change to height (PendingSince = height) and returns how many it restarted.
// A block that marks a signature scheme as broken calls it in its recovery
// maintenance, before the block's own operator step: a stake a forger placed
// gets no head start over the owners' reaction, and a change that would have
// been promoted at the end of this block is not (spec section 1, "Scheme
// break").
func RestartPendingOperatorChanges(height int64) int {
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	defer BumpStakingGeneration()
	restarted := 0
	for n := 1; n < len(liveStaking.delegated); n++ {
		t := liveStaking.delegated[n]
		if t.PendingSince != 0 {
			t.PendingSince = height
			liveStaking.putDelegated(n, t)
			restarted++
		}
	}
	return restarted
}

// OperatorAt is the operator of delegated account n for the block at height,
// read from the live staking state (zero address: none).
//
// Invariant: the state after block s holds a pending change only while
// s < PendingSince + D - 1 (D = OperatorChangeDelayBlocks), because
// PromoteDueOperators writes it at the end of block PendingSince + D - 1.
// So for any height > s, operatorAt answers what the block at height would
// see if no block between s and height recorded anything for n: the pending
// operator from PendingSince + D on, the stored one before. For height = s+1
// - every consensus reader, which judges a block against its parent's state -
// that is the stored Operator (a change due at s+1 was promoted at the end of
// s). Node-local readers ask about the next height; the fork gate asks a
// snapshot up to MinNumberOfBlocksInStake blocks below the parent about the
// block's own height. A change recorded or cleared after the state read is
// invisible, which only matters for such an older snapshot. Heights at or
// below the state's own are not history: the answer is the stored operator
// (or the pending one, if already due by then), not who operated that block.
func OperatorAt(n int, height int64) common.Address {
	if n <= 0 || n >= len(liveStaking.delegated) {
		return common.Address{}
	}
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	return common.Address{ByteValue: liveStaking.delegated[n].operatorAt(height)}
}

func operatorAt(t *StakingAccountsType, height int64) [common.AddressLength]byte {
	if t.hasPendingOperator() && height >= t.PendingSince+common.OperatorChangeDelayBlocks {
		return t.PendingOperator
	}
	return t.Operator
}

// PendingOperatorOf is the recorded change of delegated account n - the
// operator to be and the height of the first block it operates - for
// display (RPC VALS). ok is false when nothing is pending. The caller holds
// stakingRWMutex.
func PendingOperatorOf(n int) (pending [common.AddressLength]byte, effective int64, ok bool) {
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	if n <= 0 || n >= len(liveStaking.delegated) {
		return pending, 0, false
	}
	t := liveStaking.delegated[n]
	if t.PendingSince == 0 {
		return pending, 0, false
	}
	return t.PendingOperator, t.PendingSince + common.OperatorChangeDelayBlocks, true
}

// operatorCandidateOf is the candidate of t at height: the operational staker
// with the largest OWN stake (StakingAccount.OwnStake: stake locked by a
// third party does not count), then the earlier OperationalSince, then the
// smaller address. ok is false when no operational staker holds own stake.
func operatorCandidateOf(t *StakingAccountsType, height int64) ([common.AddressLength]byte, bool) {
	var selected [common.AddressLength]byte
	selectedStake := int64(0)
	selectedSince := int64(0)
	for address, staking := range t.AllStakingAccounts {
		if !staking.OperationalAccount {
			continue
		}
		own := staking.OwnStake(height)
		if own <= 0 {
			continue
		}
		if own > selectedStake ||
			(own == selectedStake &&
				(staking.OperationalSince < selectedSince ||
					(staking.OperationalSince == selectedSince && bytes.Compare(address[:], selected[:]) < 0))) {
			selectedStake = own
			selectedSince = staking.OperationalSince
			selected = address
		}
	}
	return selected, selectedStake > 0
}

// holdsOperationalStake: address has an entry in t flagged operational with
// own stake at height.
func holdsOperationalStake(t *StakingAccountsType, address [common.AddressLength]byte, height int64) bool {
	sa, ok := t.AllStakingAccounts[address]
	return ok && sa.OperationalAccount && sa.OwnStake(height) > 0
}
