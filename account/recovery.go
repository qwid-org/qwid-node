package account

import (
	"bytes"
	"sort"

	"github.com/qwid-org/qwid-node/common"
)

var zeroCommit [common.AddressLength]byte

func matured(pendingHeight, height int64) bool {
	return height >= pendingHeight && height-pendingHeight >= common.RecoveryCommitMaturityBlocks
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
	AssertWriterRole()
	return UpdateAccount(addr, height, func(acc *Account) error {
		acc.SetOpeningSpare(common.Address{ByteValue: spare, Primary: true})
		if c != zeroCommit {
			acc.SetCommitments(spare, c, height, false)
		}
		return nil
	})
}

// ConsumeRecoveryCommit: a reveal is authorised by S itself, so its next
// recovery commitment needs no maturing. The spare commitment is untouched.
// The consumed commitment's bind epoch ends with it (KEYS-12).
func (a *Account) ConsumeRecoveryCommit(next [common.AddressLength]byte) {
	a.RecoveryCommit = next
	a.RecoveryPendingCommit = zeroCommit
	if a.SparePendingCommit == zeroCommit {
		a.RecoveryPendingHeight = 0
	}
	a.RecoveryEpochCommit, a.RecoveryEpochHeight = zeroCommit, 0
}

// The bind epoch (KEYS-12). The tag of a bind is public from the moment the
// bind is in the mempool, and so is the secret S once its reveal is: a bind
// made after that - a copier's - must not count. Consensus cannot tell when a
// bind was made relative to the reveal, but it can tell when the FIRST bind
// for the effective commitment C landed (C derives from the tag,
// common.RecoveryCommitmentOfTag): that starts C's epoch, and a reveal of C
// counts only with a bind of the epoch's first common.RecoveryBindWindowBlocks
// blocks. Any bind in the window counts, so a front-runner's earlier bind
// cannot exclude the owner's; S is public from bind+359 at the earliest and a
// fork the node adopts afterwards keeps at least the blocks up to tip-128, so
// a copier's bind lands past the window. The epoch lasts until every bind of
// its window has expired; only then can a bind start a new one.

// recoveryEpochStarts reports whether a bind applied at height whose tag
// opens c starts c's bind epoch: c is the effective commitment there and no
// epoch of c runs.
func (a Account) recoveryEpochStarts(c [common.AddressLength]byte, height int64) bool {
	return c != zeroCommit && c == a.EffectiveRecoveryCommit(height) &&
		(a.RecoveryEpochCommit != c ||
			height >= a.RecoveryEpochHeight+common.RecoveryBindWindowBlocks+common.RecoveryBindExpiryBlocks)
}

// InRecoveryEpoch reports whether a bind made at bindHeight lies in the
// window of c's bind epoch - the only binds a reveal of c may use.
func (a Account) InRecoveryEpoch(c [common.AddressLength]byte, bindHeight int64) bool {
	return c != zeroCommit && a.RecoveryEpochCommit == c && a.RecoveryEpochHeight <= bindHeight &&
		bindHeight < a.RecoveryEpochHeight+common.RecoveryBindWindowBlocks
}

// inRecoveryEpochTail reports whether a bind applied at height whose tag
// opens c lies in the tail of c's running epoch: c is the effective
// commitment, past the epoch's window and before a new epoch can start.
func (a Account) inRecoveryEpochTail(c [common.AddressLength]byte, height int64) bool {
	e := a.RecoveryEpochHeight + common.RecoveryBindWindowBlocks
	return c != zeroCommit && c == a.EffectiveRecoveryCommit(height) && a.RecoveryEpochCommit == c &&
		e <= height && height < e+common.RecoveryBindExpiryBlocks
}

// ApplyRecoveryBind is a bind's effect at height (KEYS-12), judged on the
// state the block has built so far. It refuses no bind - the caller takes the
// fee either way - and reports whether the bind was stored:
//   - an identity with commitments (HasCommitments, the notion the address
//     reveal is refused by) stores only a bind whose tag opens its effective
//     commitment at height: only such a bind can ever be revealed. A bind of
//     any other commitment - still pending, a change still held in escrow or
//     multisig, a next commitment a fork has not installed - starts no epoch,
//     lies outside every window of that commitment once in force, and a
//     stored copy would hold the payload for one to two expiry periods (delta
//     review M1, re-check R1);
//   - a bind of the effective commitment in the tail of its running epoch is
//     not stored either: no reveal could ever use it (past this window, below
//     the next epoch's start), and a stored copy would turn the owner's later
//     bind of the same payload into a repeat outside every window (review F1);
//   - otherwise - an identity without commitments (the address reveal's
//     case), or a bind of the effective commitment - the first bind per
//     (identity, tag, payload) is stored (AddRecoveryBind), and only a stored
//     bind may start the commitment's epoch - a repeat starts nothing (review
//     F2).
func ApplyRecoveryBind(identity common.Address, tag, payload [32]byte, height int64) (bool, error) {
	AssertWriterRole()
	c := common.RecoveryCommitmentOfTag(tag).ByteValue
	a := GetAccount(identity.ByteValue, height) // normalised: a pending commitment here has not matured
	if a.HasCommitments() && (c != a.EffectiveRecoveryCommit(height) || a.inRecoveryEpochTail(c, height)) {
		return false, nil
	}
	if !AddRecoveryBind(common.RecoveryBindKey(identity, tag, payload),
		RecoveryBind{Identity: identity.ByteValue, Payload: payload, Height: height}) {
		return false, nil
	}
	return true, noteRecoveryEpoch(identity.ByteValue, tag, height)
}

// noteRecoveryEpoch is a stored bind's effect on its identity: a bind whose
// tag opens the identity's effective commitment, with no epoch of it running,
// starts one at height. Any other bind writes nothing to the account.
func noteRecoveryEpoch(identity [common.AddressLength]byte, tag [32]byte, height int64) error {
	AssertWriterRole()
	c := common.RecoveryCommitmentOfTag(tag).ByteValue
	if !GetAccount(identity, height).recoveryEpochStarts(c, height) {
		return nil
	}
	return UpdateAccount(identity, height, func(a *Account) error {
		a.RecoveryEpochCommit, a.RecoveryEpochHeight = c, height
		return nil
	})
}

func SetAccountCommitments(addr, spare, c [common.AddressLength]byte, height int64, opening bool) error {
	AssertWriterRole()
	return UpdateAccount(addr, height, func(acc *Account) error {
		acc.SetCommitments(spare, c, height, opening)
		return nil
	})
}

func ConsumeAccountRecoveryCommit(addr, next [common.AddressLength]byte, height int64) error {
	AssertWriterRole()
	return UpdateAccount(addr, height, func(acc *Account) error {
		acc.ConsumeRecoveryCommit(next)
		return nil
	})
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
	AssertWriterRole()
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
	AssertWriterRole()
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	if b, ok := nativeAccounts.bind(key); ok {
		nativeAccounts.bindExpiry.remove(KeyBindExpiry(b.Height, key))
		nativeAccounts.put(TypeRecoveryBind, string(key[:]), nil)
	}
}

// PruneRecoveryBinds bounds the store: binds cost a fee, and expire.
func PruneRecoveryBinds(height int64) int {
	AssertWriterRole()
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
