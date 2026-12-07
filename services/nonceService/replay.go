package nonceServices

import (
	"bytes"
	"sync"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Nonce replay guard (S2-08). A valid nonce for the next height could be
// replayed at will, and every copy re-saved the oracle and vote data, peeked
// 5000 pool transactions, built a merkle tree, checked and broadcast a
// candidate block. Each nonce is now acted on once. It is claimed only after
// its signature and producer authorization passed, so a forged message can't
// pre-empt the real nonce; entries for heights below the tip are dropped.
var (
	seenNoncesMu sync.Mutex
	seenNonces   = map[[32]byte]int64{}
)

func nonceAlreadyProcessed(hash [32]byte) bool {
	seenNoncesMu.Lock()
	defer seenNoncesMu.Unlock()
	_, ok := seenNonces[hash]
	return ok
}

// claimNonce marks a verified nonce as processed and reports whether this is
// its first sight.
func claimNonce(hash [32]byte, height, tip int64) bool {
	seenNoncesMu.Lock()
	defer seenNoncesMu.Unlock()
	for k, hgt := range seenNonces {
		if hgt <= tip-1 {
			delete(seenNonces, k)
		}
	}
	if _, ok := seenNonces[hash]; ok {
		return false
	}
	seenNonces[hash] = height
	return true
}

func resetSeenNonces() {
	seenNoncesMu.Lock()
	seenNonces = map[[32]byte]int64{}
	seenSenders = map[senderHeight]bool{}
	seenNoncesMu.Unlock()
}

type senderHeight struct {
	sender [common.AddressLength]byte
	height int64
}

// seenSenders: the validators whose nonce for a height was acted on, and
// whether that nonce counts (blocks.ProofCounts on our tip, KEYS-04).
var seenSenders = map[senderHeight]bool{}

// slotClaim is what the node does with a nonce after its replay checks.
type slotClaim int

const (
	// slotRefused: not acted on.
	slotRefused slotClaim = iota
	// slotActs: acted on; the stores keep what they hold for the height.
	slotActs
	// slotReplaces: acted on, and the nonce replaces the non-counting one
	// stored for its validator and height (KEYS-04).
	slotReplaces
)

// acceptNonceFrom decides, after a nonce's signature and its sender's
// authorization passed, whether to act on it (audit 2026-11-13). One nonce
// per validator and height: distinct nonces cost a validator nothing, and each
// made every receiver build a block candidate. Our own nonces are exempt -
// they are the once-a-second trigger of our production. A nonce sent from a
// clock more than MaxBlockForwardInTime away from ours is not acted on.
//
// KEYS-04: with the primary live, a validator holding an eligible spare
// counts only with the second signature on its nonce. A forger of the
// primary could send a one-signature nonce of the validator first, and the
// real one was refused here. So counts (blocks.ProofCounts on our tip) is
// asked when the slot is free or holds a nonce that does not count: a
// counting nonce takes the slot of a non-counting one (slotReplaces) - once,
// since a counting nonce is final and nothing is judged for its slot again.
// Our own nonces are acted on whatever the slot holds, but the stores follow
// the slot: a copy of our nonce that does not count never stays over one
// that does.
func acceptNonceFrom(sender, self common.Address, sendingTime, now, height, tip int64, counts func() bool) slotClaim {
	return acceptNonceShaped(sender, self, sendingTime, now, height, tip, true, counts)
}

// nonceMayCount is the cheap shape test in front of the KEYS-04 predicate
// (final fix wave N5): a nonce can count where the slot's earlier nonce did
// not only if it is signed in the spare slot (it counts while the primary is
// paused) or carries a well-formed second-signature field. A primary-signed
// nonce without one cannot, whatever the registry says - so it is refused
// before blocks.ProofCounts loads a block or verifies a signature.
func nonceMayCount(tx *transactionsDefinition.Transaction) bool {
	sig := tx.GetSignature().GetBytes()
	if len(sig) > 0 && sig[0] != 0 {
		return true
	}
	sig2, _, ok := transactionsDefinition.NonceSecondSignature(*tx)
	return ok && len(sig2) >= 2 && sig2[0] == 1
}

// acceptNonceShaped is acceptNonceFrom with the nonce's shape verdict
// (nonceMayCount): a nonce that cannot count is refused for a slot holding a
// non-counting nonce without running counts.
func acceptNonceShaped(sender, self common.Address, sendingTime, now, height, tip int64, mayCount bool, counts func() bool) slotClaim {
	own := sender.ByteValue == self.ByteValue
	if !own {
		if d := sendingTime - now; d > common.MaxBlockForwardInTime || -d > common.MaxBlockForwardInTime {
			return slotRefused
		}
	}
	k := senderHeight{sender.ByteValue, height}
	refused := slotRefused
	if own {
		refused = slotActs
	}
	seenNoncesMu.Lock()
	for e := range seenSenders {
		if e.height <= tip-1 {
			delete(seenSenders, e)
		}
	}
	counted, seen := seenSenders[k]
	seenNoncesMu.Unlock()
	if seen && (counted || !mayCount) {
		return refused
	}
	// Judged outside the lock: it reads the key registry and may verify a
	// signature.
	c := counts()
	seenNoncesMu.Lock()
	defer seenNoncesMu.Unlock()
	counted, seen = seenSenders[k]
	switch {
	case !seen:
		seenSenders[k] = c
		return slotActs
	case !counted && c:
		seenSenders[k] = true
		return slotReplaces
	}
	return refused
}

// dropReplayRecordsAbove is the nonce service's rewind hook (AUD-M10): it
// forgets the nonces and senders recorded for heights above target + 1, the
// heights of the abandoned branch, so the new branch's nonce of the same
// validator and height is acted on. Records for target + 1 are nonces on the
// kept tip and stay: a reset to the current tip (a block that failed to
// apply) abandons nothing and must not open a second slot per validator.
func dropReplayRecordsAbove(target int64) {
	seenNoncesMu.Lock()
	defer seenNoncesMu.Unlock()
	for k, hgt := range seenNonces {
		if hgt > target+1 {
			delete(seenNonces, k)
		}
	}
	for k := range seenSenders {
		if k.height > target+1 {
			delete(seenSenders, k)
		}
	}
}

func init() {
	services.RegisterRewindHook(dropReplayRecordsAbove)
}

// nonceBuiltOn reports whether a nonce's OptData names tipHash as its parent
// (OptData = height(8) || parent hash(32) || ..., generateNonceMsg).
func nonceBuiltOn(optData, tipHash []byte) bool {
	return len(tipHash) == common.HashLength && len(optData) >= 8+common.HashLength &&
		bytes.Equal(optData[8:8+common.HashLength], tipHash)
}

// admitNonce decides, after a nonce's signature and its sender's role were
// checked, whether to act on it. A nonce of another node built on a parent
// other than our tip - validator or attester - is dropped first (AUD-M10):
// it can never count in our next block (attestations and the fresh oracle
// proofs of attestationCount must be on the block's parent), and claiming
// its replay slots refused the same node's nonce on our tip for the same
// height, and SaveOracleProof/SaveAttestation kept the stale one. The sender
// is not penalised - honest nodes on a competing tip send these. Our own
// nonces (the once-a-second production trigger) are exempt. Then the replay
// rules: once per nonce, once per validator and height - save that a nonce
// that counts replaces one that does not (KEYS-04, acceptNonceFrom).
func admitNonce(role nonceRole, tx *transactionsDefinition.Transaction, tipHash []byte, nonceHash [32]byte, sender, self common.Address, sendingTime, now, height, tip int64, counts func() bool) slotClaim {
	if sender.ByteValue != self.ByteValue && !nonceBuiltOn(tx.TxData.OptData, tipHash) {
		return slotRefused
	}
	if !claimNonce(nonceHash, height, tip) { // S2-08: concurrent duplicate
		return slotRefused
	}
	return acceptNonceShaped(sender, self, sendingTime, now, height, tip, nonceMayCount(tx), counts)
}

// nonceRefusedUnjudged is admitNonce's refusals that need no judgement of
// whether the nonce counts, decided before anything is recorded (ruling R2,
// AUD5-3A-3): a nonce of another node off our tip (AUD-M10), outside the
// sending-time window, already processed, or for a slot that is final - a
// counting nonce stored, or a non-counting one and this nonce cannot count
// (nonceMayCount). needCounts is false when admitNonce would decide without
// asking whether the nonce counts (our own nonce on a final slot), so
// blocks.ProofCounts runs only for a nonce that can still be acted on and
// before its hash or slot is claimed. It reads the replay records only.
func nonceRefusedUnjudged(tx *transactionsDefinition.Transaction, tipHash []byte, nonceHash [32]byte, sender, self common.Address, sendingTime, now, height int64) (refused, needCounts bool) {
	own := sender.ByteValue == self.ByteValue
	if !own {
		if !nonceBuiltOn(tx.TxData.OptData, tipHash) {
			return true, false
		}
		if d := sendingTime - now; d > common.MaxBlockForwardInTime || -d > common.MaxBlockForwardInTime {
			return true, false
		}
	}
	seenNoncesMu.Lock()
	_, processed := seenNonces[nonceHash]
	counted, seen := seenSenders[senderHeight{sender.ByteValue, height}]
	seenNoncesMu.Unlock()
	if processed {
		return true, false
	}
	if seen && (counted || !nonceMayCount(tx)) {
		return !own, false
	}
	return false, true
}

var (
	tipHashLogMu   sync.Mutex
	tipHashLogLast int64
)

// shouldLogMissingTipHash rate-limits the log of a tip hash that could not be
// loaded (every nonce of another node is dropped meanwhile): once a minute.
func shouldLogMissingTipHash(now int64) bool {
	tipHashLogMu.Lock()
	defer tipHashLogMu.Unlock()
	if now-tipHashLogLast < 60 {
		return false
	}
	tipHashLogLast = now
	return true
}
