package nonceServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// AUD-M10: the replay records of a branch the node rewound away from must
// not refuse the new branch's nonce of the same validator and height. The
// rewind calls the registered hooks (services.NotifyRewind).
func TestM10RewindClearsReplayRecordsAbove(t *testing.T) {
	resetSeenNonces()
	defer resetSeenNonces()
	var self, other common.Address
	self.ByteValue[0], other.ByteValue[0] = 1, 2
	now := int64(1_000_000)
	// Old tip 59: the validator's nonce for 60 is acted on.
	stale := [32]byte{0xAA}
	if !claimNonce(stale, 60, 59) || !acceptNonceFrom(other, self, now, now, 60, 59) {
		t.Fatal("control: first nonce for 60 refused")
	}
	// A failed block re-applies the current tip (reset to 59): nothing is
	// abandoned, so the one-nonce-per-validator-and-height rule still holds.
	services.NotifyRewind(59)
	if acceptNonceFrom(other, self, now+1, now+1, 60, 59) {
		t.Fatal("a reset to the current tip let a second nonce of the same validator for the same height in")
	}
	if !nonceAlreadyProcessed(stale) {
		t.Fatal("a reset to the current tip forgot a nonce on that tip")
	}
	// A real rewind to 58, then another block 59': the nonce for 60 on 59'
	// is the replacement and must be acted on.
	services.NotifyRewind(58)
	if nonceAlreadyProcessed(stale) {
		t.Fatal("the abandoned branch's nonce record survived the rewind")
	}
	repl := [32]byte{0xBB}
	if !claimNonce(repl, 60, 59) {
		t.Fatal("the replacement nonce was refused by claimNonce")
	}
	if !acceptNonceFrom(other, self, now+2, now+2, 60, 59) {
		t.Fatal("the replacement nonce of the same validator and height was refused after the rewind")
	}
	// ... and the rule holds again on the new tip.
	if acceptNonceFrom(other, self, now+3, now+3, 60, 59) {
		t.Fatal("a second nonce on the new tip was accepted")
	}
}

func m10Nonce(parent byte) *transactionsDefinition.Transaction {
	opt := make([]byte, 8+common.HashLength+16)
	opt[8] = parent
	tx := &transactionsDefinition.Transaction{}
	tx.TxData.OptData = opt
	return tx
}

// AUD-M10 variant without a rewind: an attester nonce built on a block that
// is not our tip (a competing or stale one) is dropped before it claims the
// replay slot, so the nonce on our tip is still acted on. Validator nonces
// keep their former path, and the replay rule on our tip is unchanged.
func TestM10OffTipAttesterNonceDoesNotBlockTheRightOne(t *testing.T) {
	resetSeenNonces()
	defer resetSeenNonces()
	var self, attester common.Address
	self.ByteValue[0], attester.ByteValue[0] = 1, 3
	now := int64(1_000_000)
	tip := make([]byte, common.HashLength)
	tip[0] = 0x11

	if admitNonce(roleAttester, m10Nonce(0x22), tip, [32]byte{1}, attester, self, now, now, 60, 59) {
		t.Fatal("an attester nonce on a non-tip parent was acted on")
	}
	if !admitNonce(roleAttester, m10Nonce(0x11), tip, [32]byte{2}, attester, self, now, now, 60, 59) {
		t.Fatal("the attester's nonce on our tip was refused after an off-tip one")
	}
	if admitNonce(roleAttester, m10Nonce(0x11), tip, [32]byte{3}, attester, self, now+1, now+1, 60, 59) {
		t.Fatal("a second attester nonce on our tip for the same height was accepted")
	}
	if admitNonce(roleAttester, m10Nonce(0x11), nil, [32]byte{4}, self, self, now, now, 60, 59) {
		t.Fatal("an attester nonce was acted on without a known tip")
	}
	var validator common.Address
	validator.ByteValue[0] = 4
	if !admitNonce(roleValidator, m10Nonce(0x22), tip, [32]byte{5}, validator, self, now, now, 60, 59) {
		t.Fatal("a validator nonce took the attester-only parent check")
	}
}
