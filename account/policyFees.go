package account

import (
	"errors"

	"github.com/qwid-org/qwid-node/common"
)

// PolicyFeeWindow is the length, in blocks, of the window an account with a
// policy in force has its fees summed over (about a day). Consensus from
// blocks.policyFeeActivation on.
const PolicyFeeWindow int64 = 8640

// PolicyFeesAt is what a counts against its two limits in the block at height:
// the sums of the running window, or nothing once it has passed.
func (a Account) PolicyFeesAt(height int64) (ordinary, rescue int64) {
	if a.PolicyFeeStart == 0 || height >= a.PolicyFeeStart+PolicyFeeWindow {
		return 0, 0
	}
	return a.PolicyFees, a.PolicyRescueFees
}

// AddPolicyFee counts a fee paid in the block at height, opening a new window
// when none runs. A fee of nothing opens none.
func (a *Account) AddPolicyFee(fee int64, rescue bool, height int64) error {
	if fee < 0 || height <= 0 {
		return errors.New("policy fee: a negative fee or no block")
	}
	if fee == 0 {
		return nil
	}
	ordinary, saved := a.PolicyFeesAt(height)
	start := a.PolicyFeeStart
	if ordinary == 0 && saved == 0 {
		start = height
	}
	sum := &ordinary
	if rescue {
		sum = &saved
	}
	total, ok := common.AddInt64Checked(*sum, fee)
	if !ok {
		return errors.New("policy fee: the sum overflows")
	}
	*sum = total
	a.PolicyFeeStart, a.PolicyFees, a.PolicyRescueFees = start, ordinary, saved
	return nil
}
