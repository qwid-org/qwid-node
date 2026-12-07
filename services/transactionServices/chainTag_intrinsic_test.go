package transactionServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Stage 2A: intrinsicVerifyFailure re-verifies a signature outside
// Transaction.verify. It must check the same tagged message: on the bare hash
// every honest transaction would be an "intrinsic failure" and nodes would
// ban their honest relays.

// signBare signs the bare transaction hash - what a pre-2A wallet signed.
func (k m1Key) signBare(t *testing.T, tx *transactionsDefinition.Transaction) {
	t.Helper()
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	raw, err := k.s.Sign(tx.Hash.GetBytes())
	if err != nil {
		t.Fatal(err)
	}
	tx.Signature, err = common.GetSignatureFromBytes(append([]byte{0}, raw...), k.addr)
	if err != nil {
		t.Fatal(err)
	}
}

func TestIntrinsicFailureUsesTaggedMessage(t *testing.T) {
	settledHeight(t)
	sender := m1NewKey(t)
	m1Fund(t, []common.Address{sender.addr})
	sender.register(t)

	honest := sender.signed(t, m1Transfer(sender.addr, 5_000_000, 1))
	if intrinsicVerifyFailure(honest) {
		t.Fatal("an honest tagged transaction is judged an intrinsic failure")
	}
	bare := m1Transfer(sender.addr, 5_000_000, 2)
	sender.signBare(t, &bare)
	if !intrinsicVerifyFailure(bare) {
		t.Fatal("a signature over the bare hash is not an intrinsic failure")
	}
	common.SetChainTagForTest(t, [32]byte{0xB1, 0xFF})
	if !intrinsicVerifyFailure(honest) {
		t.Fatal("a transaction signed under another network's tag is not an intrinsic failure")
	}
}
