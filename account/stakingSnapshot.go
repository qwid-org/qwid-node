package account

import (
	"bytes"
	"fmt"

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
	if s == nil || delegatedAccount <= 0 || delegatedAccount >= len(s.accounts) {
		return false
	}
	totals := delegatedTotalsOf(s.accounts)
	selected, ok := eligibleOperatorOf(s.accounts, &totals, delegatedAccount, height)
	return ok && bytes.Equal(selected[:], operator.GetBytes())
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
	if s == nil || delegatedAccount <= 0 || delegatedAccount >= len(s.accounts) {
		return false
	}
	totals := delegatedTotalsOf(s.accounts)
	if _, validator := eligibleOperatorOf(s.accounts, &totals, delegatedAccount, height); validator {
		return false
	}
	selected := operatorAt(&s.accounts[delegatedAccount], height)
	var none [common.AddressLength]byte
	if selected == none || totals[delegatedAccount] < common.MinStakingForAttester || !bytes.Equal(selected[:], operator.GetBytes()) {
		return false
	}
	return maturedStakeOf(s.accounts, delegatedAccount, height-1, common.MinNumberOfBlocksInStake) >= common.MinStakingForAttester
}
