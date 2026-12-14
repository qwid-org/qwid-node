package blocks_test

import (
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"math/rand"
	"testing"
)

func TestFeesNeverDistributedAndSupplyEquationEveryBlock(t *testing.T) {
	c := newAccountParityChain(t)
	operator := account.GetAccount(c.Op.Addr.ByteValue, 0)
	operator.SpareCommit = [common.AddressLength]byte{0x71, 0x71}
	account.SetAccountForTest(operator)
	owner := account.GetAccount(c.X.Addr.ByteValue, 0)
	owner.MultiSignNumber = 1
	owner.MultiSignAddresses = [][common.AddressLength]byte{c.Op.Addr.ByteValue}
	account.SetAccountForTest(owner)
	var main transactionsDefinition.Transaction
	var heldAt int64
	recipient := common.Address{ByteValue: [common.AddressLength]byte{0: 17, 19: 23}}
	r := rand.New(rand.NewSource(31650))
	for i := 0; i < 50; i++ {
		parent := c.Tip
		tx := c.Tx(t, recipient, nil)
		tx.TxData.Amount = 1 + r.Int63n(100)
		var refund int64
		if i == 0 {
			hold := transactionsDefinition.RequiredHoldFee(tx, owner)
			if err := transactionsDefinition.ApplyHoldFee(&tx, hold); err != nil {
				t.Fatal(err)
			}
			c.X.SignTx(t, &tx)
			main = tx
			heldAt = parent.GetHeader().Height + 1
		} else {
			tx.TxParam.Sender = c.Op.Addr
			if i == 4 {
				tx.TxData.Amount = 0
				tx.TxParam.MultiSignTx = main.Hash
				elapsed := parent.GetHeader().Height + 1 - heldAt
				refund = transactionsDefinition.MultiSigHoldSlots(owner) * (common.HoldFee(common.MaxTransactionInMultiSigPool) - common.HoldFee(elapsed))
				if refund <= 0 {
					t.Fatal("expected a hold fee refund")
				}
			}
			c.Op.SignTx(t, &tx)
		}
		before := account.Totals()
		fee, err := tx.CalcFee()
		if err != nil {
			t.Fatal(err)
		}
		applied := c.Next(t, tx)
		after := account.Totals()
		if got, want := after.Rewards-before.Rewards, blocks.NoAttestationSettlement(parent).Minted; got != want {
			t.Fatalf("height %d rewards increased by %d, minted %d", applied.GetHeader().Height, got, want)
		}
		if got := applied.BlockFee - parent.BlockFee; got != fee-refund {
			t.Fatalf("height %d fee delta %d, fee %d, refund %d", applied.GetHeader().Height, got, fee, refund)
		}
		if after.Balances+after.Staked+after.Rewards+applied.BlockFee != applied.GetBlockSupply() {
			t.Fatalf("height %d supply equation", applied.GetHeader().Height)
		}
	}
}
