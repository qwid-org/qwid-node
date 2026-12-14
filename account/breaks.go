package account

// Scheme breaks without a walk (stage 3F, design 7.1, D4, ruling R8): the
// chain keeps the sorted heights of the blocks that marked a scheme as broken
// (record 0x08), and every reader applies them to the stored account instead
// of a walk voiding every pending group in the break block.
//
// Today's eager walks, which the lazy rule reproduces exactly (shown by
// TestLazyBreakVoidEqualsEagerWalk against them):
//
//   - VoidPendingPolicies(b), run in a break block INSTEAD of
//     PromoteDuePolicies: a policy pending at t (PolicyPendingHeight) is
//     promoted at the end of block t+M-1 when no break intervenes, so a break
//     b voids it iff t <= b <= t+M-1 (a policy set in the break block itself
//     included - the walk runs after the block's transactions);
//   - VoidPendingRecoveryCommits(b): a pending pair set at t
//     (RecoveryPendingHeight) survives a break b only if matured(t, b), i.e.
//     b >= t+M, so it is voided iff t <= b <= t+M-1.
//
// One interval for both groups, M = common.RecoveryCommitMaturityBlocks.

import (
	"slices"
	"sort"

	"github.com/qwid-org/qwid-node/common"
)

// VoidedByBreak reports whether a pending group set at pendingHeight is
// voided by one of the break heights (ascending): some break b with
// pendingHeight <= b <= pendingHeight + M - 1. One binary search.
func VoidedByBreak(pendingHeight int64, breaks []int64) bool {
	i := sort.Search(len(breaks), func(i int) bool { return breaks[i] >= pendingHeight })
	return i < len(breaks) && breaks[i]-pendingHeight < common.RecoveryCommitMaturityBlocks
}

// NormaliseAccount is the stored account a as every reader at height sees
// it (design 7.1): a pending policy a break voided is dropped, so is a
// pending commitment pair a break voided (both by VoidedByBreak, as today's
// walks drop them: the pending fields cleared), then the pending pair
// matured by height is promoted (today's promoteMatured). A pending policy
// that is due stays pending: it moves into force only through
// PromoteDuePolicies at its due block (design 7.2). a itself is not changed;
// the result shares a's signer lists, which nothing here writes into.
func NormaliseAccount(a Account, breaks []int64, height int64) Account {
	if a.HasPendingPolicy() && VoidedByBreak(a.PolicyPendingHeight, breaks) {
		a.clearPendingPolicy()
	}
	if (a.RecoveryPendingCommit != zeroCommit || a.SparePendingCommit != zeroCommit) &&
		VoidedByBreak(a.RecoveryPendingHeight, breaks) {
		a.RecoveryPendingCommit, a.SparePendingCommit, a.RecoveryPendingHeight = zeroCommit, zeroCommit, 0
	}
	a.promoteMatured(height)
	return a
}

// RecordSchemeBreak commits the height before end-of-block policy promotion.
func RecordSchemeBreak(height int64) {
	AssertWriterRole()
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	i, found := slices.BinarySearch(nativeAccounts.breaks, height)
	if found {
		return
	}
	next := slices.Insert(slices.Clone(nativeAccounts.breaks), i, height)
	nativeAccounts.put(TypeSchemeBreaks, "", EncodeSchemeBreaks(next))
	nativeAccounts.breaks = next
}

func SchemeBreaks() []int64 {
	accountsRWMutex.RLock()
	defer accountsRWMutex.RUnlock()
	return slices.Clone(nativeAccounts.breaks)
}

func (f *accountFamily) normalised(addr [common.AddressLength]byte, height int64) Account {
	a, _ := f.account(addr)
	return NormaliseAccount(a, f.breaks, height)
}
