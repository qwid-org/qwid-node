package account

import (
	"bytes"
	"fmt"
	"sync/atomic"

	"github.com/qwid-org/qwid-node/common"
)

// StakingSnapshot is a stored staking checkpoint read WITHOUT touching the live
// state (StakingAccounts), so a node can judge a block on another branch
// against the stake of that block's parent while its own chain stays where it
// is (audit 2026-12-04 H2: the pre-rewind gate). It answers the producer
// eligibility questions block validation asks of the live state.
type StakingSnapshot struct {
	// Height is the height the checkpoint was stored at.
	Height   int64
	accounts *[256]StakingAccountsType
}

// ReadStakingSnapshotNear reads the staking checkpoint stored at height, or the
// nearest one below it no more than maxGap blocks lower. Snapshots are stored
// once per sync batch, so the exact height often has none; a gap larger than
// maxGap is refused rather than guessed across.
func ReadStakingSnapshotNear(height, maxGap int64) (*StakingSnapshot, error) {
	at, ok := NearestStakingSnapshotHeight(height, maxGap)
	if !ok {
		return nil, fmt.Errorf("no staking snapshot within %d blocks at or below height %d", maxGap, height)
	}
	return ReadStakingSnapshotAt(at)
}

// NearestStakingSnapshotHeight is the height ReadStakingSnapshotNear reads,
// without reading it.
func NearestStakingSnapshotHeight(height, maxGap int64) (int64, bool) {
	for h := height; h >= 0 && h >= height-maxGap; h-- {
		if StakingAccountsStoredAtHeight(h) {
			return h, true
		}
	}
	return 0, false
}

// ReadStakingSnapshotAt reads the staking checkpoint stored at exactly height.
func ReadStakingSnapshotAt(height int64) (*StakingSnapshot, error) {
	s, err := readStakingShards(height)
	if err != nil {
		return nil, err
	}
	return &StakingSnapshot{Height: height, accounts: s}, nil
}

// IsTop128StakingNode is account.IsTop128StakingNode over the snapshot, for
// the block at height (any height above the snapshot's; see OperatorAt).
func (s *StakingSnapshot) IsTop128StakingNode(delegatedAccount int, operator common.Address, height int64) bool {
	return s.View().IsTop128StakingNode(delegatedAccount, operator, height)
}

// OperatorAt is account.OperatorAt over the snapshot.
func (s *StakingSnapshot) OperatorAt(delegatedAccount int, height int64) common.Address {
	if s == nil || delegatedAccount <= 0 || delegatedAccount >= len(s.accounts) {
		return common.Address{}
	}
	return common.Address{ByteValue: operatorAt(&s.accounts[delegatedAccount], height)}
}

// MaturedStakeInDelegatedAccount is account.MaturedStakeInDelegatedAccount over
// the snapshot.
func (s *StakingSnapshot) MaturedStakeInDelegatedAccount(n int, height, window int64) int64 {
	if s == nil {
		return 0
	}
	return maturedStakeOf(s.accounts, n, height, window)
}

// IsAttester is account.IsAttester over the snapshot (AUD5-3A-5): operator
// operates delegatedAccount for the block at height, the account cannot
// produce, and it holds MinStakingForAttester matured over
// MinNumberOfBlocksInStake blocks. Node-local readers (the fork gate, the
// lottery evidence of linked headers) ask it; block validation keeps asking
// the live account.IsAttester.
func (s *StakingSnapshot) IsAttester(delegatedAccount int, operator common.Address, height int64) bool {
	return s.View().IsAttester(delegatedAccount, operator, height)
}

// snapshotTotalsComputed counts the delegated totals computed over
// snapshots (View), for the tests.
var snapshotTotalsComputed atomic.Int64

// SnapshotTotalsComputedForTest is the number of SnapshotView values made so
// far.
func SnapshotTotalsComputedForTest() int64 { return snapshotTotalsComputed.Load() }

// SnapshotView is a staking snapshot with its delegated totals computed once
// (AUD5-3A-5 fix round 1): a reader asking many eligibility questions of one
// snapshot - the lottery evidence judges up to 255 accounts per header - pays
// the O(staking entries) totals once, not per question. Its answers are the
// snapshot's own. A nil view answers false to everything.
type SnapshotView struct {
	s      *StakingSnapshot
	totals [256]int64
}

// View computes the snapshot's delegated totals once; nil for a nil snapshot.
func (s *StakingSnapshot) View() *SnapshotView {
	if s == nil {
		return nil
	}
	snapshotTotalsComputed.Add(1)
	return &SnapshotView{s: s, totals: delegatedTotalsOf(s.accounts)}
}

// IsTop128StakingNode is StakingSnapshot.IsTop128StakingNode on the view.
func (v *SnapshotView) IsTop128StakingNode(delegatedAccount int, operator common.Address, height int64) bool {
	if v == nil || delegatedAccount <= 0 || delegatedAccount >= len(v.s.accounts) {
		return false
	}
	selected, ok := eligibleOperatorOf(v.s.accounts, &v.totals, delegatedAccount, height)
	return ok && bytes.Equal(selected[:], operator.GetBytes())
}

// IsAttester is StakingSnapshot.IsAttester on the view.
func (v *SnapshotView) IsAttester(delegatedAccount int, operator common.Address, height int64) bool {
	if v == nil || delegatedAccount <= 0 || delegatedAccount >= len(v.s.accounts) {
		return false
	}
	if _, validator := eligibleOperatorOf(v.s.accounts, &v.totals, delegatedAccount, height); validator {
		return false
	}
	selected := operatorAt(&v.s.accounts[delegatedAccount], height)
	var none [common.AddressLength]byte
	if selected == none || v.totals[delegatedAccount] < common.MinStakingForAttester || !bytes.Equal(selected[:], operator.GetBytes()) {
		return false
	}
	return maturedStakeOf(v.s.accounts, delegatedAccount, height-1, common.MinNumberOfBlocksInStake) >= common.MinStakingForAttester
}
