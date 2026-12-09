package keyactions

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/qwid-org/qwid-node/common"
)

// PendingCommitmentChange reads the node's PEND reply for identity (final fix
// wave C5) and returns the hash of a commitment change the identity has
// pending - in the main pool, or held in the escrow or multisig pool (a main
// transaction, not an approval). From a policy account a second "Set
// recovery commitment" while one is held would lock a second hold fee, and
// from any account a second one in the main pool pays a second fee for
// nothing. The node finds the identity's entries in each whole pool before
// it caps its answer at 50 (stage 2C task 1, M-7). An unreadable reply stops planning.
func PendingCommitmentChange(pendReply []byte, identity common.Address) (string, error) {
	var entries []struct {
		Hash      string `json:"hash"`
		Sender    string `json:"sender"`
		Recipient string `json:"recipient"`
		Approves  string `json:"approves"`
	}
	if err := json.Unmarshal(pendReply, &entries); err != nil || entries == nil {
		return "", errors.New("the node did not return pending transactions - try again")
	}
	for _, e := range entries {
		if e.Sender == "" || e.Recipient == "" || e.Hash == "" {
			return "", errors.New("the node returned an incomplete pending transaction - try again")
		}
		if e.Approves == "" && strings.EqualFold(e.Sender, identity.GetHex()) &&
			strings.EqualFold(e.Recipient, common.RecoveryCommitAddress.GetHex()) {
			return e.Hash, nil
		}
	}
	return "", nil
}

// PendingCommitmentRefusal is the message for a pending commitment change.
func PendingCommitmentRefusal(hash string) string {
	return "a recovery commitment change of this account is already pending (tx " + hash +
		"): wait until it settles - from an escrow account after its delay, from a multisig account once approved - " +
		"or cancel it, before setting another"
}
