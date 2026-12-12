package nonceServices

import (
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/oracles"
	"github.com/qwid-org/qwid-node/services"
)

// M10: a rewind that runs while a nonce on the old tip is being recorded -
// after its tip was read, before it was saved - used to have dropped the
// abandoned heights' records already, so the stale attestation stayed. The
// rewind's drop now waits for the receipt and removes what it saved.
func TestM10RewindDuringNonceReceiptLeavesNoStaleRecord(t *testing.T) {
	resetSeenNonces()
	defer resetSeenNonces()
	oracles.DropAttestationsAbove(0)
	defer oracles.DropAttestationsAbove(0)
	primary, _, identity, tipHash := wiringChain(t)
	var self common.Address
	self.ByteValue[0] = 0xEE
	now := common.GetCurrentTimeStampInSecond()
	tx := wiringNonce(t, identity, tipHash, now, 1, primary, nil)
	var nonceHash [32]byte
	copy(nonceHash[:], tx.GetHash().GetBytes())

	rewound := make(chan struct{})
	saved := beforeNonceSave
	beforeNonceSave = func() {
		// A rewind to 98 abandons our tip 99 and the nonces built on it.
		go func() {
			services.DropAbandonedNonceRecords(98)
			close(rewound)
		}()
		select {
		case <-rewound:
		case <-time.After(300 * time.Millisecond):
		}
	}
	t.Cleanup(func() { beforeNonceSave = saved })

	if !recordNonce(roleAttester, &tx, 99, nonceHash, identity, self, common.GetDelegatedAccountAddress(1), 1, 100) {
		t.Fatal("setup: the nonce on our tip was not recorded")
	}
	select {
	case <-rewound:
	case <-time.After(5 * time.Second):
		t.Fatal("the rewind's drop never ran")
	}
	if got := oracles.GenerateAttestations(100); len(got) != 0 {
		t.Fatalf("%d attestation(s) of the abandoned tip survived a rewind that ran during their receipt", len(got))
	}
	seenNoncesMu.Lock()
	_, seen := seenSenders[senderHeight{identity.ByteValue, 100}]
	seenNoncesMu.Unlock()
	if seen {
		t.Fatal("the abandoned tip's replay slot survived the rewind")
	}
}
