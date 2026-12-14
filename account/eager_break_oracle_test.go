package account

import "github.com/qwid-org/qwid-node/common"

// VoidPendingRecoveryCommits runs when a block marks a signature scheme as
// broken (blocks.brokenSlots). Pending commitments may have been written with
// a key of that scheme, so only those that matured before the break survive
// (promoted); the rest are dropped. Returns how many accounts lost some.
func VoidPendingRecoveryCommits(height int64) int {
	defer TakeWriterForTest()()

	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	dropped := 0
	for k := range nativeAccounts.records(TypeAccount, nil) {
		acc, _ := nativeAccounts.account([common.AddressLength]byte([]byte(k)))
		if acc.RecoveryPendingCommit == zeroCommit && acc.SparePendingCommit == zeroCommit {
			continue
		}
		acc.promoteMatured(height)
		if acc.RecoveryPendingCommit != zeroCommit || acc.SparePendingCommit != zeroCommit {
			dropped++
			acc.RecoveryPendingCommit, acc.SparePendingCommit, acc.RecoveryPendingHeight = zeroCommit, zeroCommit, 0
		}
		if err := nativeAccounts.store(acc); err != nil {
			panic(err)
		}
	}
	return dropped
}

// VoidPendingPolicies runs in a block that marks a signature scheme as
// broken, INSTEAD of PromoteDuePolicies: every pending policy is dropped -
// it may have been signed with a key of the broken scheme - including one
// whose last waiting block is this one. That is the boundary of recovery
// commitments (VoidPendingRecoveryCommits keeps only a commitment matured by
// height, P + W <= height) and of pending operator changes (restarted, not
// promoted, at the end of the break block): a policy survives a break only
// when it took force at the end of an earlier block. Returns how many were
// dropped. height is the break block's (for the log; nothing is promoted).
func VoidPendingPolicies(height int64) int {
	defer TakeWriterForTest()()

	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	n := 0
	for key := range nativeAccounts.records(TypeAccount, nil) {
		acc, _ := nativeAccounts.account([common.AddressLength]byte([]byte(key)))
		if !acc.HasPendingPolicy() {
			continue
		}
		n++
		acc.clearPendingPolicy()
		if err := nativeAccounts.store(acc); err != nil {
			panic(err)
		}
	}
	return n
}
