package oracles

import (
	"fmt"
	"sort"
	"sync"

	"github.com/qwid-org/qwid-node/common"
)

// Attestations (docs/SPEC_attestation_difficulty.md): the signed nonces of
// attesting operators, kept per delegated account for the producer to embed.
// They never feed the price or the votes.
var (
	attestations        = make(map[uint8]oracleProof)
	attestationsRWMutex sync.RWMutex
)

// SaveAttestation stores an attesting operator's signed nonce for height,
// keeping one per delegated account: the first received for its newest
// height (the node acts on one nonce per validator and height).
func SaveAttestation(delegatedAccount common.Address, height int64, txBytes []byte) error {
	return saveAttestation(delegatedAccount, height, txBytes, false)
}

// ReplaceAttestation is SaveAttestation that also replaces the attestation
// stored for the same height: the nonce service's KEYS-04 replacement of a
// nonce that does not count (blocks.ProofCounts) by one that does.
func ReplaceAttestation(delegatedAccount common.Address, height int64, txBytes []byte) error {
	return saveAttestation(delegatedAccount, height, txBytes, true)
}

func saveAttestation(delegatedAccount common.Address, height int64, txBytes []byte, replace bool) error {
	id, err := common.GetIDFromDelegatedAccountAddress(delegatedAccount)
	if err != nil {
		return err
	}
	if id <= 0 || id >= 256 {
		return fmt.Errorf("delegated account is invalid: %d", id)
	}
	attestationsRWMutex.Lock()
	defer attestationsRWMutex.Unlock()
	if p, ok := attestations[uint8(id)]; !ok || p.height < height || (replace && p.height == height) {
		cp := make([]byte, len(txBytes))
		copy(cp, txBytes)
		attestations[uint8(id)] = oracleProof{height: height, txBytes: cp}
	}
	return nil
}

// GenerateAttestations returns the stored attestations for exactly height -
// an attestation counts only in the block it attests the parent of - in
// ascending delegated-account order.
func GenerateAttestations(height int64) [][]byte {
	attestationsRWMutex.RLock()
	defer attestationsRWMutex.RUnlock()
	ids := make([]uint8, 0, len(attestations))
	for id, p := range attestations {
		if p.height == height {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(a, b int) bool { return ids[a] < ids[b] })
	out := make([][]byte, 0, len(ids))
	for _, id := range ids {
		out = append(out, attestations[id].txBytes)
	}
	return out
}

// DropAttestationsAbove forgets the attestations for heights above height
// (AUD-M10). A rewind calls it with the new tip + 1, like
// DropSubmissionsAbove: an entry from the abandoned branch would otherwise
// refuse the replacement for its height (only a strictly newer height
// replaces an entry), and the producer would discard it as built on another
// parent - losing the attestation's reward and lottery weight. Entries for
// tip + 1 are built on the kept tip and stay. Between rewinds the store holds
// only attestations on our tip (the nonce service drops attester nonces on
// any other parent before they are saved), so the first one for a height
// remains the right one to keep.
func DropAttestationsAbove(height int64) {
	attestationsRWMutex.Lock()
	defer attestationsRWMutex.Unlock()
	for id, p := range attestations {
		if p.height > height {
			delete(attestations, id)
		}
	}
}
