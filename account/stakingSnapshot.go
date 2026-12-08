package account

import (
	"fmt"
	"sync/atomic"

	"github.com/qwid-org/qwid-node/common"
)

// StakingSnapshot is a stored staking checkpoint read WITHOUT touching the live
// state (stakingState), so a node can judge a block on another branch
// against the stake of that block's parent while its own chain stays where it
// is (audit 2026-12-04 H2: the pre-rewind gate). It answers the producer
// eligibility questions block validation asks of the live state.
type StakingSnapshot struct {
	// Height is the height the checkpoint was stored at.
	Height  int64
	records [256]Delegated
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
	f, err := readStakingFamily(height)
	if err != nil {
		return nil, err
	}
	return &StakingSnapshot{Height: height, records: f.delegated}, nil
}

// snapshotFromShards folds each entry's capped deposit steps once when reading
// the checkpoint. Later views need only the delegated records.
func snapshotFromShards(height int64, shards *[256]StakingAccountsType) (*StakingSnapshot, error) {
	s := &StakingSnapshot{Height: height}
	for id := range shards {
		t := &shards[id]
		d := Delegated{StakeChangedAt: t.StakeChangedAt, Operator: t.Operator, PendingOperator: t.PendingOperator, PendingSince: t.PendingSince, RandCommit: t.RandCommit, RandCommitHeight: t.RandCommitHeight}
		for _, sa := range t.AllStakingAccounts {
			sum, ok := common.AddInt64Checked(d.Total, sa.StakedBalance)
			if !ok || sa.StakedBalance < 0 {
				return nil, fmt.Errorf("invalid stake total for delegated account %d", id)
			}
			d.Total = sum
			if sa.StakedBalance > 0 {
				d.Stakers++
				deposits := MaturityWindowDeposits(sa, height, common.MinNumberOfBlocksInStake)
				var err error
				d.Schedule, err = ApplyScheduleDelta(d.Schedule, nil, EntrySteps(sa.StakedBalance, deposits))
				if err != nil {
					return nil, err
				}
			}
		}
		s.records[id] = d
	}
	return s, nil
}

// IsTop128StakingNode is account.IsTop128StakingNode over the snapshot, for
// the block at height (any height above the snapshot's; see OperatorAt).
func (s *StakingSnapshot) IsTop128StakingNode(delegatedAccount int, operator common.Address, height int64) bool {
	return s.ViewAt(height).IsTop128StakingNode(delegatedAccount, operator)
}

// OperatorAt is account.OperatorAt over the snapshot.
func (s *StakingSnapshot) OperatorAt(delegatedAccount int, height int64) common.Address {
	if s == nil || delegatedAccount <= 0 || delegatedAccount >= len(s.records) {
		return common.Address{}
	}
	return common.Address{ByteValue: s.records[delegatedAccount].operatorAt(height)}
}

// MaturedStakeInDelegatedAccount is account.MaturedStakeInDelegatedAccount over
// the snapshot.
func (s *StakingSnapshot) MaturedStakeInDelegatedAccount(n int, height int64) int64 {
	if s == nil || !inView(n) {
		return 0
	}
	d := &s.records[n]
	return MaturedAt(d.Total, d.Schedule, height)
}

// IsAttester is account.IsAttester over the snapshot (AUD5-3A-5): operator
// operates delegatedAccount for the block at height, the account cannot
// produce, and it holds MinStakingForAttester matured over
// MinNumberOfBlocksInStake blocks. Node-local readers (the fork gate, the
// lottery evidence of linked headers) ask it; block validation keeps asking
// the live account.IsAttester.
func (s *StakingSnapshot) IsAttester(delegatedAccount int, operator common.Address, height int64) bool {
	return s.ViewAt(height).IsAttester(delegatedAccount, operator)
}

// snapshotTotalsComputed counts the views built over snapshots (ViewAt), for
// the tests.
var snapshotTotalsComputed atomic.Int64

// SnapshotTotalsComputedForTest is the number of views built over snapshots
// so far.
func SnapshotTotalsComputedForTest() int64 { return snapshotTotalsComputed.Load() }

// ViewAt is the snapshot's DelegatedView for the block at height (any height
// above the snapshot's; see OperatorAt): a reader asking many eligibility
// questions of one snapshot - the lottery evidence judges up to 255 accounts
// per header - walks the staking entries once, not per question (AUD5-3A-5
// fix round 1). Its answers are the snapshot's own. nil for a nil snapshot.
func (s *StakingSnapshot) ViewAt(height int64) *DelegatedView {
	if s == nil {
		return nil
	}
	snapshotTotalsComputed.Add(1)
	return NewDelegatedView(&s.records, height)
}
