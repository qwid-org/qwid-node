package blocks

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Delegated account 512 is DEX operation 0, which does not exist: the fee is
// paid, the amount stays. From the activation block a block carrying such a
// transaction is invalid; below it the block applies as it always did.
func TestBlockWithAccount512(t *testing.T) {
	for name, past := range map[string]int64{"last block below": -1, "activation": 0, "block after": 1} {
		for data, opt := range map[string][]byte{"no data": nil, "order data": transactionsDefinition.DexOrderOptData(1, 0)} {
			t.Run(name+", "+data, func(t *testing.T) {
				c := newSwitchChain(t)
				c.sealParent(t)
				h := c.parent.GetHeader().Height + 1
				t.Cleanup(SetPolicyFeeActivationForTest(h - past))
				to := common.GetDelegatedAccountAddress(512)
				tx := signedTx(t, c.x, to, 5_000, h-1, 7)
				tx.TxData.OptData = opt
				tx.GasUsage = tx.MinGasUsage()
				c.x.sign(t, &tx)
				before := balanceOf(t, c.x.addr)
				_, err := applyRealBlock(t, realBlock(t, c.opA, h, c.parent, nil, seedOf(1), tx), c.parent)
				if past >= 0 {
					if !errors.Is(err, ErrNoDexOperation) {
						t.Fatalf("the block was answered %v", err)
					}
					return
				}
				if err != nil {
					t.Fatalf("a block below the activation is refused: %v", err)
				}
				if got, want := balanceOf(t, c.x.addr), before-feeOf(t, tx); got != want || account.GetAccount(to.ByteValue, h).Balance != 0 {
					t.Fatalf("sender has %d, want %d", got, want)
				}
			})
		}
	}
}

// The producer drops one at every height and keeps the payment beside it.
func TestProducerDropsAccount512(t *testing.T) {
	c := newPolicyFeeCase(t, "plain")
	t.Cleanup(SetPolicyFeeActivationForTest(1 << 40))
	bad := signedTx(t, c.owner, common.GetDelegatedAccountAddress(512), 1, common.GetHeight(), 1)
	good := signedTx(t, c.owner, testAddress(0x71), 1, common.GetHeight(), 2)
	if kept := keptOf(t, bad, good); len(kept) != 1 || kept[0].Hash != good.Hash {
		t.Fatalf("kept %d transactions", len(kept))
	}
	if transactionsPool.PoolsTx.TransactionExists(bad.Hash.GetBytes()) {
		t.Fatal("still pooled")
	}
}
