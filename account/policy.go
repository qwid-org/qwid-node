package account

import (
	"bytes"
	"fmt"
	"reflect"
	"sort"

	"github.com/qwid-org/qwid-node/common"
)

// Account policies mature (stage 2C, spec section 4). A policy transaction
// writes only the pending fields; the fields in force (TransactionDelay,
// MultiSignNumber, MultiSignAddresses) change at the end of block
// PolicyPendingHeight + RecoveryCommitMaturityBlocks - 1, so the first block
// judged under the policy is PolicyPendingHeight +
// RecoveryCommitMaturityBlocks. Until then the account is a plain account.
// A block that marks a scheme as broken promotes nothing and voids every
// pending policy. A policy in force never changes.

// HasPendingPolicy reports whether a policy waits to take force.
func (a Account) HasPendingPolicy() bool {
	return a.PendingTransactionDelay != 0 || a.PendingMultiSignNumber != 0
}

// PolicyInForce reports whether the account is an escrow or multisig account.
func (a Account) PolicyInForce() bool {
	return a.TransactionDelay > 0 || a.MultiSignNumber > 0
}

// PolicyTakesForceAt is the first block judged under a's pending policy
// (0 when nothing is pending).
func PolicyTakesForceAt(a Account) int64 {
	if !a.HasPendingPolicy() {
		return 0
	}
	return a.PolicyPendingHeight + common.RecoveryCommitMaturityBlocks
}

// policyDue: the pending policy moves into force at the end of this block.
func policyDue(a Account, height int64) bool {
	return a.HasPendingPolicy() && height >= a.PolicyPendingHeight+common.RecoveryCommitMaturityBlocks-1
}

func (a *Account) clearPendingPolicy() {
	a.PendingTransactionDelay, a.PendingMultiSignNumber = 0, 0
	a.PendingMultiSignAddresses, a.PolicyPendingHeight = nil, 0
}

// promotePendingPolicy moves the pending policy into force.
func (a *Account) promotePendingPolicy() {
	a.TransactionDelay = a.PendingTransactionDelay
	a.MultiSignNumber = a.PendingMultiSignNumber
	a.MultiSignAddresses = nil
	if len(a.PendingMultiSignAddresses) > 0 {
		a.MultiSignAddresses = append([][common.AddressLength]byte(nil), a.PendingMultiSignAddresses...)
	}
	a.clearPendingPolicy()
}

// PolicyShapeRefusal checks a policy's values: escrow or multisig, never
// both; a delay within (0, MaxTransactionDelay]; a multisig threshold of at
// least 1 and at most its signers, without a repeated signer; signers only
// with a threshold. All zero is no policy, refused too.
func PolicyShapeRefusal(delay int64, number uint8, signers [][common.AddressLength]byte) error {
	return PolicyShapeRefusalWithin(delay, number, signers, common.MaxTransactionDelay)
}

// PolicyShapeRefusalWithin is PolicyShapeRefusal against maxDelay instead of
// the process's MaxTransactionDelay: genesis judges its policies by its own
// max_transaction_delay.
func PolicyShapeRefusalWithin(delay int64, number uint8, signers [][common.AddressLength]byte, maxDelay int64) error {
	switch {
	case delay > 0 && number > 0:
		return fmt.Errorf("an account cannot be made both escrow and multisig")
	case delay < 0:
		return fmt.Errorf("escrow delay must be larger than 0")
	case delay > maxDelay:
		return fmt.Errorf("escrow delay must be at most %d blocks", maxDelay)
	case number == 0 && len(signers) > 0:
		return fmt.Errorf("multisig signers given without a number of approvals")
	case delay == 0 && number == 0:
		return fmt.Errorf("no policy")
	case len(signers) > 255:
		return fmt.Errorf("at most 255 multisig signers")
	case int(number) > len(signers):
		return fmt.Errorf("multisig needs %d approvals of %d signers", number, len(signers))
	}
	seen := map[[common.AddressLength]byte]bool{}
	for _, s := range signers {
		if seen[s] {
			return fmt.Errorf("multisig signer %x named twice", s)
		}
		seen[s] = true
	}
	return nil
}

// SetPendingPolicy records a policy transaction of block height for the
// account at addr: pending, replacing any pending one and restarting its
// week. Refused when the account is unknown, has a policy in force, or the
// values are no policy (PolicyShapeRefusal).
func SetPendingPolicy(addr [common.AddressLength]byte, delay int64, number uint8, signers [][common.AddressLength]byte, height int64) error {
	if err := PolicyShapeRefusal(delay, number, signers); err != nil {
		return err
	}
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	acc := nativeAccounts.AllAccounts[addr]
	acc.Address = addr
	if acc.PolicyInForce() {
		return fmt.Errorf("account %x already has a policy in force and cannot be modified", addr)
	}
	acc.PendingTransactionDelay, acc.PendingMultiSignNumber = delay, number
	acc.PendingMultiSignAddresses = nil
	if len(signers) > 0 {
		acc.PendingMultiSignAddresses = append([][common.AddressLength]byte(nil), signers...)
	}
	acc.PolicyPendingHeight = height
	nativeAccounts.AllAccounts[addr] = acc
	pendingPolicyIndexLocked()[addr] = struct{}{}
	return nil
}

// CancelPendingPolicy clears the pending policy of the account at addr and
// reports whether there was one. An account with a policy in force has none
// pending.
func CancelPendingPolicy(addr [common.AddressLength]byte) bool {
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	acc, ok := nativeAccounts.AllAccounts[addr]
	if !ok || !acc.HasPendingPolicy() {
		return false
	}
	acc.clearPendingPolicy()
	nativeAccounts.AllAccounts[addr] = acc
	delete(pendingPolicyIndexLocked(), addr)
	return true
}

// PromoteDuePolicies is the end-of-block step: every pending policy whose
// last waiting block is height (or earlier) takes force. Returns how many.
// Walks only the accounts with a pending policy, in address order.
func PromoteDuePolicies(height int64) int {
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	return promoteDuePoliciesLocked(height)
}

func promoteDuePoliciesLocked(height int64) int {
	idx := pendingPolicyIndexLocked()
	n := 0
	for _, addr := range sortedPolicyAddrs(idx) {
		acc, ok := nativeAccounts.AllAccounts[addr]
		if !ok || !acc.HasPendingPolicy() {
			delete(idx, addr)
			continue
		}
		if !policyDue(acc, height) {
			continue
		}
		acc.promotePendingPolicy()
		nativeAccounts.AllAccounts[addr] = acc
		delete(idx, addr)
		n++
	}
	return n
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
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	idx := pendingPolicyIndexLocked()
	n := 0
	for _, addr := range sortedPolicyAddrs(idx) {
		acc, ok := nativeAccounts.AllAccounts[addr]
		if ok && acc.HasPendingPolicy() {
			acc.clearPendingPolicy()
			nativeAccounts.AllAccounts[addr] = acc
			n++
		}
		delete(idx, addr)
	}
	return n
}

// The index of accounts with a pending policy, so the per-block step does
// not walk every account. It is derived, node-local and never part of the
// state root: a superset of the accounts with a pending policy in
// nativeAccounts.AllAccounts, kept by the setters above and rebuilt from the state
// whenever that map is replaced (a snapshot load, a rewind or reset, a map
// installed at start-up or by a test) - detected by the map's identity, and
// done explicitly in LoadAccounts. The index holds the map it was built
// from, so that map cannot be freed and its address reused by a new one:
// comparing the two maps' identities is exact. Guarded by accountsRWMutex.
var pendingPolicies struct {
	of  map[[common.AddressLength]byte]Account
	set map[[common.AddressLength]byte]struct{}
}

// pendingPolicyIndexLocked returns the index for the current account map,
// rebuilding it when the map was replaced. The caller holds accountsRWMutex
// for writing.
func pendingPolicyIndexLocked() map[[common.AddressLength]byte]struct{} {
	if pendingPolicies.set == nil || !sameMap(pendingPolicies.of, nativeAccounts.AllAccounts) {
		rebuildPendingPolicyIndexLocked()
	}
	return pendingPolicies.set
}

func rebuildPendingPolicyIndexLocked() {
	set := map[[common.AddressLength]byte]struct{}{}
	for addr, acc := range nativeAccounts.AllAccounts {
		if acc.HasPendingPolicy() {
			set[addr] = struct{}{}
		}
	}
	pendingPolicies.set = set
	pendingPolicies.of = nativeAccounts.AllAccounts
}

// sameMap reports whether a and b are the same map (not equal contents).
// a is kept alive by the index, so a different live map cannot share its
// address.
func sameMap(a, b map[[common.AddressLength]byte]Account) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return reflect.ValueOf(a).UnsafePointer() == reflect.ValueOf(b).UnsafePointer()
}

func sortedPolicyAddrs(idx map[[common.AddressLength]byte]struct{}) [][common.AddressLength]byte {
	keys := make([][common.AddressLength]byte, 0, len(idx))
	for k := range idx {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return bytes.Compare(keys[i][:], keys[j][:]) < 0 })
	return keys
}
