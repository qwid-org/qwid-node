package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Audit 2026-12-15 (consensus): a commitment change of an opened account
// verified under ANY key registered to it, also one a newer key of the same
// scheme has replaced. The owner rotates away from K1 because K1 may be
// known to somebody else; that somebody could still set the account's
// recovery commitment. Only the account's current key of the signing scheme,
// as of the parent, signs a commitment change.
func TestCommitmentChangeOnlyByTheCurrentKey(t *testing.T) {
	owner := registeredStageBKey(t) // K1, registered at height 0
	fund(owner.addr)
	k2 := freshPrimaryKey(t)
	const rotation = 200
	if err := registerPubKey(enclosed(t, k2, owner.addr, true), rotation, pubkeys.Slot2, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	change := func(signer stageBKey, nonce int64) transactionsDefinition.Transaction {
		tx := transactionsDefinition.Transaction{
			TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: owner.addr, SendingTime: 1, Nonce: nonce},
			TxData:  transactionsDefinition.TxData{Pubkey: enclosed(t, signer, owner.addr, true)},
			Height:  common.GetHeight(), GasPrice: 1, GasUsage: 1_000_000,
		}
		tx.TxData.Recipient, tx.TxData.OptData = transactionsDefinition.CommitmentRegistration(testAddress(0x77), nil)
		signer.sign(t, &tx)
		return tx
	}
	verifyAsOf := func(tx transactionsDefinition.Transaction, asOf int64) bool {
		return tx.VerifyAsOf(common.SigName(), common.SigName2(), false, false, asOf)
	}
	byK1, byK2 := change(owner, 1), change(k2, 2)

	// A block before the rotation is judged by the key current then.
	if !verifyAsOf(byK1, rotation-1) {
		t.Fatal("a change signed by K1 before the rotation does not verify as of then")
	}
	if verifyAsOf(byK2, rotation-1) {
		t.Fatal("a change signed by K2 verifies before K2 was registered")
	}
	// From the rotation on K1 signs none - also one made (pooled) before it.
	if verifyAsOf(byK1, rotation) || verifyNow(byK1) {
		t.Fatal("a change signed by the replaced key K1 verifies after the rotation")
	}
	if !verifyAsOf(byK2, rotation) || !verifyNow(byK2) {
		t.Fatal("a change signed by the current key K2 does not verify")
	}
	// The pool lets the stale one go, and keeps the current one.
	if err := transactionsDefinition.KeyRegistrationDead(byK1, rotation, false, false); err == nil {
		t.Fatal("the pool keeps a commitment change signed by a replaced key")
	}
	if err := transactionsDefinition.KeyRegistrationDead(byK2, rotation, false, false); err != nil {
		t.Fatalf("the pool drops the current key's change: %v", err)
	}
	if err := transactionsDefinition.KeyRegistrationDead(byK1, rotation-1, false, false); err != nil {
		t.Fatalf("before the rotation K1's change is alive: %v", err)
	}
}
