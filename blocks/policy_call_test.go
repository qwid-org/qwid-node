package blocks

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// GHSA-c2h2-72j8-w5rx: no contract runs for an escrow or multisig account, so
// its call would settle as a payment to the contract. It is refused; a payment
// to the contract, and data sent to an ordinary address, are not.
func TestPolicyAccountCannotCallAContract(t *testing.T) {
	for kind, refuses := range map[string]bool{"multisig": true, "escrow": true, "plain": false} {
		t.Run(kind, func(t *testing.T) {
			c := newPolicyFeeCase(t, kind)
			contract := common.Address{ByteValue: [20]byte{0: 0xC0, 19: 0xDE}}
			State.SetCode(contract, []byte{0x60, 0x00, 0x60, 0x00, 0xf3})
			to := func(a common.Address, data []byte) transactionsDefinition.Transaction {
				return c.tx(t, 10_000, 60_000, func(tx *transactionsDefinition.Transaction) {
					tx.TxData.Recipient, tx.TxData.OptData = a, data
				})
			}
			call := to(contract, []byte{1, 2, 3, 4})
			if err := PolicyCallRefusal(call, c.h); errors.Is(err, ErrPolicyCall) != refuses {
				t.Fatalf("contract call: %v", err)
			}
			if n := c.kept(t, call); (n == 0) != refuses {
				t.Fatalf("the producer keeps %d of 1", n)
			}
			if transactionsPool.PoolsTx.TransactionExists(call.Hash.GetBytes()) == refuses {
				t.Fatal("pooled after the filter:", !refuses)
			}
			for name, tx := range map[string]transactionsDefinition.Transaction{
				"payment to the contract": to(contract, nil),
				"data to a plain address": to(c.shop.addr, []byte{1, 2, 3, 4}),
			} {
				if err := PolicyCallRefusal(tx, c.h); err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				if n := c.kept(t, tx); n != 1 {
					t.Fatalf("%s: the producer drops it", name)
				}
			}
		})
	}
}
