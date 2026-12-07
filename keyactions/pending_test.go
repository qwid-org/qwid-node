package keyactions

import (
	"encoding/json"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// Final fix wave C5: "Set recovery commitment" is refused while one is pending.
func TestPendingCommitmentChange(t *testing.T) {
	var id, other common.Address
	id.ByteValue[19], other.ByteValue[19] = 1, 2
	reply := func(entries ...map[string]string) []byte {
		b, _ := json.Marshal(entries)
		return b
	}
	held := map[string]string{"hash": "aa", "sender": id.GetHex(), "recipient": common.RecoveryCommitAddress.GetHex(), "pool": "escrow"}
	if h, ok := PendingCommitmentChange(reply(held), id); !ok || h != "aa" {
		t.Fatal("a held commitment change of the identity was not found")
	}
	approval := map[string]string{"hash": "bb", "sender": id.GetHex(), "recipient": common.RecoveryCommitAddress.GetHex(), "approves": "aa"}
	transfer := map[string]string{"hash": "cc", "sender": id.GetHex(), "recipient": other.GetHex()}
	foreign := map[string]string{"hash": "dd", "sender": other.GetHex(), "recipient": common.RecoveryCommitAddress.GetHex()}
	if _, ok := PendingCommitmentChange(reply(approval, transfer, foreign), id); ok {
		t.Fatal("an approval, a transfer or another identity's change counted")
	}
	if _, ok := PendingCommitmentChange([]byte("Timeout"), id); ok {
		t.Fatal("an unreadable reply found a pending change")
	}
}
