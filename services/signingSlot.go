package services

import (
	"bytes"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
)

// ErrSigningKeyUnreadable: this node could not read its own key registry to
// decide which key it may sign with (AUD5-3A-3, design section 1c). Nothing
// is signed that round - no nonce, no header - and nobody is judged; the
// next round reads again.
var ErrSigningKeyUnreadable = errors.New("cannot read this node's registered keys")

// localSigningFaultLogInterval bounds the signing decisions' local-fault line
// to one a minute: they run about once a second.
const localSigningFaultLogInterval = time.Minute

// lastLocalSigningFaultLog is when that line was last logged (unix
// nanoseconds). One limiter for every signing decision (SigningSlot, nonce
// creation, block creation, canProduce/canEmit).
var lastLocalSigningFaultLog atomic.Int64

// noteLocalSigningFault logs, at most once a minute, that this node signed
// nothing because it could not read its key registry; it reports whether it
// logged.
func noteLocalSigningFault(err error) bool {
	now := time.Now().UnixNano()
	last := lastLocalSigningFaultLog.Load()
	if now-last < int64(localSigningFaultLogInterval) || !lastLocalSigningFaultLog.CompareAndSwap(last, now) {
		return false
	}
	logger.GetLogger().Printf("LOCAL STORAGE FAULT: %v - nothing signed this round: %v", ErrSigningKeyUnreadable, err)
	return true
}

// NoteLocalSigningFault is noteLocalSigningFault for the other services
// (the nonce service's emit decisions): one shared once-a-minute line.
func NoteLocalSigningFault(err error) { noteLocalSigningFault(err) }

// signingSlot picks the slot this node may sign with: the preferred one, else
// the other, provided the slot's scheme is live and the node's key of that
// scheme is registered on-chain. ok=false means no such slot exists - the
// node then must not sign anything peers would verify (nonces, headers):
// such a signature reads as a forgery and gets the node banned, cutting it
// off from the chain it can still follow.
func signingSlot(preferred bool, paused func(primary bool) bool, registered func(primary bool) bool) (primary bool, ok bool) {
	for _, slot := range []bool{preferred, !preferred} {
		if !paused(slot) && registered(slot) {
			return slot, true
		}
	}
	return preferred, false
}

// SigningSlot is signingSlot against the node's current scheme config and the
// live key registry. ownPrimary/ownSecondary are this node's public keys: a
// slot counts as registered only when THAT key is - two schemes can share a
// key length (Falcon-512 and Falcon-padded-512, 897 bytes), so a registered
// key of the right length may be a superseded scheme's, and signing with the
// node's unregistered new key would read as a forgery. A registry that
// cannot be read answers "no slot" (false, false): nothing is signed this
// round, and the fault is logged at most once a minute.
func SigningSlot(addr common.Address, preferred bool, ownPrimary, ownSecondary []byte) (bool, bool) {
	primary, ok, err := SigningSlotChecked(addr, preferred, ownPrimary, ownSecondary)
	if err != nil {
		noteLocalSigningFault(err)
		return false, false
	}
	return primary, ok
}

// SigningSlotChecked is SigningSlot that reports a registry read fault
// (ErrSigningKeyUnreadable wrapping pubkeys.ErrRegistryRead) instead of
// logging it, so a caller can tell "no registered key" from "cannot read":
// the first is an operator's task, the second this node's storage.
func SigningSlotChecked(addr common.Address, preferred bool, ownPrimary, ownSecondary []byte) (bool, bool, error) {
	var fault error
	paused := func(primary bool) bool {
		if primary {
			return common.IsPaused()
		}
		return common.IsPaused2()
	}
	registered := func(primary bool) bool {
		n, own := common.PubKeyLength2(), ownSecondary
		if primary {
			n, own = common.PubKeyLength(), ownPrimary
		}
		if len(own) == 0 || fault != nil {
			return false
		}
		// Only keys in force: one a scheme break voided verifies nowhere.
		reg, err := ownKeyInForce(addr, own, n, nil)
		if err != nil {
			fault = err
			return false
		}
		return reg
	}
	primary, ok := signingSlot(preferred, paused, registered)
	if fault != nil {
		return false, false, fault
	}
	return primary, ok, nil
}

// OwnKeyInForce reports whether own, a public key of length n, is one of
// addr's keys in force; with slotPrimary set, only among the keys of that
// slot. A registry that cannot be read is ErrSigningKeyUnreadable wrapping
// pubkeys.ErrRegistryRead, never "not registered".
func OwnKeyInForce(addr common.Address, own []byte, slotPrimary bool) (bool, error) {
	return ownKeyInForce(addr, own, len(own), &slotPrimary)
}

func ownKeyInForce(addr common.Address, own []byte, n int, slotPrimary *bool) (bool, error) {
	addrs, err := pubkeys.LoadAddressesAsOf(addr, pubkeys.NoHeightLimit)
	if errors.Is(err, pubkeys.ErrRegistryRead) {
		return false, fmt.Errorf("%w: %w", ErrSigningKeyUnreadable, err)
	}
	if err != nil {
		return false, nil
	}
	for _, a := range addrs {
		if slotPrimary != nil && a.Primary != *slotPrimary {
			continue
		}
		pk, err := pubkeys.LoadPubKey(a.GetBytes())
		if errors.Is(err, pubkeys.ErrRegistryRead) {
			return false, fmt.Errorf("%w: %w", ErrSigningKeyUnreadable, err)
		}
		if err == nil && len(pk.GetBytes()) == n && bytes.Equal(pk.GetBytes(), own) {
			return true, nil
		}
	}
	return false, nil
}
