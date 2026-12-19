package account

import (
	"bytes"
	"encoding/binary"
	"math"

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

// A touched position retains its parent stake until the block's operator step.
type parentStakers struct {
	count uint32
	held  map[[20]byte]bool
}

var stakersBefore [256]parentStakers

func markOperatorTouched(n int, addr [20]byte, previousStake int64) {
	if !operatorTouched[n] {
		stakersBefore[n] = parentStakers{count: liveStaking.delegated[n].Stakers}
		operatorTouched[n] = true
	}
	before := &stakersBefore[n]
	if before.count == 1 {
		if before.held == nil {
			before.held = make(map[[20]byte]bool)
		}
		if _, ok := before.held[addr]; !ok {
			before.held[addr] = previousStake > 0
		}
	}
}

// ResetOperatorTriggers forgets the accounts marked so far. Block application
// calls it before the block's first transaction, so a block that failed
// half-way leaves no mark behind.
func ResetOperatorTriggers() {
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	defer BumpStakingGeneration()
	operatorTouched = [256]bool{}
	stakersBefore = [256]parentStakers{}
}

// RecordTouchedOperatorCandidates records the candidate of every delegated
// account the block at height touched (RecordOperatorCandidate) and clears
// the marks.
func RecordTouchedOperatorCandidates(height int64) {
	AssertWriterRole()
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	defer BumpStakingGeneration()
	for n := 1; n < len(operatorTouched); n++ {
		if operatorTouched[n] {
			recordLiveOperatorCandidate(n, height, &stakersBefore[n])
		}
	}
	operatorTouched = [256]bool{}
	stakersBefore = [256]parentStakers{}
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
	AssertWriterRole()
	if n <= 0 || n >= len(liveStaking.delegated) {
		return
	}
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	defer BumpStakingGeneration()
	recordLiveOperatorCandidate(n, height, nil)
}

func (f *stakingFamily) candidate(n int, height int64) (best [20]byte) {
	var ownBest, sinceBest int64
	f.candidates.from(string([]byte{byte(n)}), func(k string) bool {
		if int(k[0]) != n {
			return false
		}
		stake := math.MaxInt64 - int64(binary.BigEndian.Uint64([]byte(k[1:9])))
		if stake < ownBest {
			return false
		}
		addr := [20]byte([]byte(k[17:]))
		e := f.entry(n, addr)
		own := e.OwnStake(height)
		if own > 0 && (own > ownBest || (own == ownBest && (e.OperationalSince < sinceBest || (e.OperationalSince == sinceBest && bytes.Compare(addr[:], best[:]) < 0)))) {
			best, ownBest, sinceBest = addr, own, e.OperationalSince
		}
		// With the full key stake eligible, no later key can improve the tie breaks.
		return own != stake
	})
	return best
}

func recordLiveOperatorCandidate(n int, height int64, before *parentStakers) {
	d := liveStaking.delegated[n]
	candidate := liveStaking.candidate(n, height)
	var none [20]byte
	was := d.Operator
	// Do this during the state transition so historical views and live
	// eligibility both see the effective operator for the following block.
	if common.ConsensusRules == common.ConsensusRulesV2 && d.Total >= common.MinStakingForNode {
		eligible := func(addr [20]byte) bool {
			if addr == none {
				return false
			}
			entry := liveStaking.entry(n, addr)
			return entry.Operational && entry.OwnStake(height) >= common.MinStakingForNode
		}
		if !eligible(candidate) {
			candidate = none
		}
		if !eligible(d.Operator) {
			d.Operator = none
		}
	}
	count, held := d.Stakers, candidate != none
	if before != nil {
		count = before.count
		if was, ok := before.held[candidate]; ok {
			held = was
		}
	}
	switch {
	case candidate == d.Operator:
		d.PendingOperator, d.PendingSince = none, 0
	case height == 0 || (d.Operator == none && (count == 0 || (count == 1 && held))):
		d.Operator = candidate
		d.PendingOperator, d.PendingSince = none, 0
	case d.PendingSince == 0:
		d.PendingOperator, d.PendingSince = candidate, height
	case candidate != d.PendingOperator:
		d.PendingOperator = candidate
		if d.Operator != none {
			sa, ok := liveStaking.position(n, d.Operator)
			if ok && sa.OperationalAccount && sa.OwnStake(height) > 0 {
				d.PendingSince = height
			}
		}
	}
	// An operator that takes the account here, at once, cannot open the
	// RANDAO commitment the account's last block made: its seed comes from
	// the previous operator's wallet, and every block must reveal it while
	// it is younger than RandaoCommitExpiry - the new operator would produce
	// nothing for a day (testnet 2026-12, delegated account 8). The delayed
	// promotion clears it in applyOperatorChanges; this is the same rule for
	// the immediate one (protocol 3G-3).
	if d.Operator != none && d.Operator != was {
		d.RandCommit, d.RandCommitHeight = [common.HashLength]byte{}, 0
	}
	liveStaking.putDelegated(n, d)
}

// hasPendingOperator: a change is recorded. A change is never recorded at
// height 0 (genesis is immediate), so PendingSince 0 means none.

// PromoteDueOperators runs at the end of the block at height, after
// RecordTouchedOperatorCandidates: every change recorded at PendingSince with
// PendingSince + OperatorChangeDelayBlocks - 1 <= height becomes the
// operator, so the state the next block is judged against already names it.
// It returns the delegated accounts promoted (stage 2C hook: Task 4 clears
// their RANDAO commitment here).
func PromoteDueOperators(height int64) []int {
	AssertWriterRole()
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
	AssertWriterRole()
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
