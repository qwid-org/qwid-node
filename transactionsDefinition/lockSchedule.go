package transactionsDefinition

import "github.com/qwid-org/qwid-node/account"

// LockScheduleRefusal says why a transaction's lock fields (LockedAmount,
// ReleasePerBlock) are not valid, or nil (stage 2C, spec section 5): a lock
// releases in full within common.MaxLockBlocks - release >= ceil(locked /
// MaxLockBlocks), never 0 - and 0 <= release <= locked; 0/0 is no lock. A
// validity rule from genesis: Verify (pool admission, the block check, sync)
// and genesis allocations apply it, and the apply pass refuses the same
// (account.LockScheduleRefusal, the one rule).
func LockScheduleRefusal(locked, release int64) error {
	return account.LockScheduleRefusal(locked, release)
}
