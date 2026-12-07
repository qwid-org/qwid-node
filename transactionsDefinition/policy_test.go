package transactionsDefinition

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// Stage 2C, spec section 4 (Task 6): the transaction that cancels a pending
// account policy.

func policyCancelTx(t *testing.T, me common.Address) Transaction {
	t.Helper()
	return Transaction{
		TxParam: TxParam{Sender: me},
		TxData:  TxData{Recipient: me, OptData: append([]byte(nil), common.PolicyCancelMarker...)},
	}
}

func TestPolicyCancelShape(t *testing.T) {
	me := addr(t, 0x10)
	tx := policyCancelTx(t, me)
	if !IsPolicyCancel(tx) {
		t.Fatal("the cancel transaction was not recognised")
	}
	if tx.IsKeyRegistration() || tx.IsCommitmentRegistration() || tx.IsRecoveryBind() || tx.IsRecoveryReveal() ||
		tx.IsAddressReveal() || tx.IsApproval() || tx.IsPureRegistration() {
		t.Fatal("the cancel transaction was taken for a registration, a recovery transaction or an approval")
	}
	if _, ok := tx.CancellationTarget(); ok {
		t.Fatal("the cancel transaction was taken for an escrow cancellation")
	}
	if isDexOperation(tx.TxData.Recipient) {
		t.Fatal("the cancel transaction was taken for a DEX order")
	}
	if tx.GasUsageEstimate() != tx.MinGasUsage() {
		t.Fatalf("the cancel transaction runs no EVM, yet declares %d over its floor %d", tx.GasUsageEstimate(), tx.MinGasUsage())
	}
	bad := map[string]func(*Transaction){
		"another recipient": func(x *Transaction) { x.TxData.Recipient = addr(t, 0x40) },
		"an amount":         func(x *Transaction) { x.TxData.Amount = 1 },
		"a key":             func(x *Transaction) { x.TxData.Pubkey.ByteValue = make([]byte, 40) },
		"a lock":            func(x *Transaction) { x.TxData.LockedAmount = 1 },
		"a release rate":    func(x *Transaction) { x.TxData.ReleasePerBlock = 1 },
		"an escrow delay":   func(x *Transaction) { x.TxData.EscrowTransactionsDelay = 5 },
		"a multisig number": func(x *Transaction) { x.TxData.MultiSignNumber = 1 },
		"multisig signers": func(x *Transaction) {
			x.TxData.MultiSignAddresses = [][common.AddressLength]byte{addr(t, 0x41).ByteValue}
		},
		"an approval":         func(x *Transaction) { x.TxParam.MultiSignTx = common.BytesToHash([]byte{1}) },
		"the marker and more": func(x *Transaction) { x.TxData.OptData = append(x.TxData.OptData, 0) },
		"part of the marker":  func(x *Transaction) { x.TxData.OptData = x.TxData.OptData[:len(x.TxData.OptData)-1] },
		"no data":             func(x *Transaction) { x.TxData.OptData = nil },
		"the escrow cancellation prefix": func(x *Transaction) {
			x.TxData.OptData = CancellationOptData(common.BytesToHash([]byte{1}))
		},
	}
	for name, spoil := range bad {
		x := policyCancelTx(t, me)
		spoil(&x)
		if IsPolicyCancel(x) {
			t.Fatalf("a transaction with %s counted as a policy cancel", name)
		}
	}
}
