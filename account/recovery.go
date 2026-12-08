package account

import (
	"bytes"
	"sort"

	"github.com/qwid-org/qwid-node/common"
)

var zeroCommit [common.AddressLength]byte

func matured(pendingHeight, height int64) bool {
	return height >= pendingHeight+common.RecoveryCommitMaturityBlocks
}

// EffectiveRecoveryCommit is the recovery commitment a reveal at `height`
// must match.
func (a Account) EffectiveRecoveryCommit(height int64) [common.AddressLength]byte {
	if a.RecoveryPendingCommit != zeroCommit && matured(a.RecoveryPendingHeight, height) {
		return a.RecoveryPendingCommit
	}
	return a.RecoveryCommit
}

// EffectiveSpareCommit is the address the spare key revealed at `height`
// must have.
func (a Account) EffectiveSpareCommit(height int64) [common.AddressLength]byte {
	if a.SparePendingCommit != zeroCommit && matured(a.RecoveryPendingHeight, height) {
		return a.SparePendingCommit
	}
	return a.SpareCommit
}

// HasCommitments reports whether the account has any commitment, active or
// pending.
func (a Account) HasCommitments() bool {
	return a.RecoveryCommit != zeroCommit || a.RecoveryPendingCommit != zeroCommit ||
		a.SpareCommit != zeroCommit || a.SparePendingCommit != zeroCommit
}

// promoteMatured moves pending commitments that matured by height into the
// active ones and clears them; unmatured ones stay pending.
func (a *Account) promoteMatured(height int64) {
	if !matured(a.RecoveryPendingHeight, height) {
		return
	}
	if a.RecoveryPendingCommit != zeroCommit {
		a.RecoveryCommit = a.RecoveryPendingCommit
	}
	if a.SparePendingCommit != zeroCommit {
		a.SpareCommit = a.SparePendingCommit
	}
	a.RecoveryPendingCommit, a.SparePendingCommit, a.RecoveryPendingHeight = zeroCommit, zeroCommit, 0
}

// SetCommitments records a registration's spare and recovery commitments
// (zero = leave that one unchanged). Only the commitments that OPEN an account
// apply at once: opening means no key of the identity was public before this
// block, so no signature of it could have been forged and there is nothing
// earlier for an attacker to replace. The caller decides that from the key
// registry as of the parent block - having no commitments yet is not enough:
// an identity that published its keys first (a validator holding both) could
// have a forger of a not-yet-paused scheme plant commitments in force, out of
// reach of the break's voiding (P-02). Every other change is pending: it
// applies after RecoveryCommitMaturityBlocks, the latest change wins, and a
// scheme break voids it before then (VoidPendingRecoveryCommits).
func (a *Account) SetCommitments(spare, c [common.AddressLength]byte, height int64, opening bool) {
	if opening && !a.HasCommitments() {
		a.SpareCommit, a.RecoveryCommit = spare, c
		return
	}
	a.promoteMatured(height)
	a.SparePendingCommit, a.RecoveryPendingCommit, a.RecoveryPendingHeight = spare, c, height
}

// SetOpeningSpare puts the spare an opening registration names in force at
// once (stage 2B, KEYS-03). The opening proved it: the identity's address is
// IdentityAddress of the opening key and this spare's id, so no forged
// opening can name another. Nothing clears it afterwards - promoteMatured
// writes only non-zero commitments, VoidPendingRecoveryCommits touches only
// the pending pair - so a break that voids the opening's pending recovery
// commitment, or a later change maturing without a spare, leaves it; a rewind
// restores it with the account snapshot.
func (a *Account) SetOpeningSpare(spare common.Address) {
	a.SpareCommit = spare.ByteValue
}

// OpenAccountCommitments applies an opening registration's commitments to
// the account at addr: the spare in force at once (SetOpeningSpare) and, when
// given, the recovery commitment c as a PENDING change at height with the
// same spare - maturing after RecoveryCommitMaturityBlocks and voided by a
// break before then, like every change.
func OpenAccountCommitments(addr, spare, c [common.AddressLength]byte, height int64) error {
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	acc, _ := nativeAccounts.account(addr)
	acc.SetOpeningSpare(common.Address{ByteValue: spare, Primary: true})
	if c != zeroCommit {
		acc.SetCommitments(spare, c, height, false)
	}
	return nativeAccounts.store(acc)
}

// ConsumeRecoveryCommit: a reveal is authorised by S itself, so its next
// recovery commitment needs no maturing. The spare commitment is untouched.
func (a *Account) ConsumeRecoveryCommit(next [common.AddressLength]byte) {
	a.RecoveryCommit = next
	a.RecoveryPendingCommit = zeroCommit
	if a.SparePendingCommit == zeroCommit {
		a.RecoveryPendingHeight = 0
	}
}

func SetAccountCommitments(addr, spare, c [common.AddressLength]byte, height int64, opening bool) error {
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	acc, _ := nativeAccounts.account(addr)
	acc.SetCommitments(spare, c, height, opening)
	return nativeAccounts.store(acc)
}

func ConsumeAccountRecoveryCommit(addr, next [common.AddressLength]byte) error {
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	acc, _ := nativeAccounts.account(addr)
	acc.ConsumeRecoveryCommit(next)
	return nativeAccounts.store(acc)
}

// VoidPendingRecoveryCommits runs when a block marks a signature scheme as
// broken (blocks.brokenSlots). Pending commitments may have been written with
// a key of that scheme, so only those that matured before the break survive
// (promoted); the rest are dropped. Returns how many accounts lost some.
func VoidPendingRecoveryCommits(height int64) int {
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	dropped := 0
	for k := range nativeAccounts.rows[TypeAccount] {
		acc, _ := nativeAccounts.account([20]byte([]byte(k)))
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

type RecoveryBind struct {
	Identity [common.AddressLength]byte
	Payload  [32]byte
	Height   int64
}

func sortedBindKeys(m map[[32]byte]RecoveryBind) [][32]byte {
	keys := make([][32]byte, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return bytes.Compare(keys[i][:], keys[j][:]) < 0 })
	return keys
}

// SortRecoveryBindKeys is for the state root, which walks binds in a fixed
// order while already holding accountsRWMutex - so it takes no lock itself
// (a nested RLock deadlocks behind a waiting writer).
func SortRecoveryBindKeys(m map[[32]byte]RecoveryBind) [][32]byte {
	return sortedBindKeys(m)
}

// AddRecoveryBind keeps the FIRST bind per key (identity, tag, payload):
// repeating a bind neither refreshes its expiry nor makes it look younger.
func AddRecoveryBind(key [32]byte, b RecoveryBind) bool {
	if b.Height < 1 {
		return false
	}
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	if _, exists := nativeAccounts.bind(key); exists {
		return false
	}
	nativeAccounts.put(TypeRecoveryBind, string(key[:]), EncodeRecoveryBind(b))
	nativeAccounts.bindExpiry.add(KeyBindExpiry(b.Height, key))
	return true
}

func GetRecoveryBind(key [32]byte) (RecoveryBind, bool) {
	accountsRWMutex.RLock()
	defer accountsRWMutex.RUnlock()
	b, ok := nativeAccounts.bind(key)
	return b, ok
}

func DeleteRecoveryBind(key [32]byte) {
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	if b, ok := nativeAccounts.bind(key); ok {
		nativeAccounts.bindExpiry.remove(KeyBindExpiry(b.Height, key))
		nativeAccounts.put(TypeRecoveryBind, string(key[:]), nil)
	}
}

// PruneRecoveryBinds bounds the store: binds cost a fee, and expire.
func PruneRecoveryBinds(height int64) int {
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	if height <= common.RecoveryBindExpiryBlocks {
		return 0
	}
	bound := string(KeyBindExpiry(height-common.RecoveryBindExpiryBlocks, [32]byte{})[:8])
	for count := 0; ; count++ {
		k, ok := nativeAccounts.bindExpiry.popBefore(bound)
		if !ok {
			return count
		}
		nativeAccounts.put(TypeRecoveryBind, k[8:], nil)
	}
}
