package transactionServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// GHSA-9mf4-xj55-c58m: an escrow account's transfer declaring gas nothing uses
// is not pooled; one at the highest gas price is.
func TestPolicyAccountFeeRefusedAtAdmission(t *testing.T) {
	sender := admitAddr(0x61)
	withAdmissionState(t, map[common.Address]int64{sender: 10_000_000 * 100_000_000})
	order := func(nonce, gas int64) transactionsDefinition.Transaction {
		tx := transactionsDefinition.Transaction{
			TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender, SendingTime: 1, Nonce: nonce},
			TxData:  transactionsDefinition.TxData{Recipient: admitAddr(0x62), Amount: 1},
			Height:  common.GetHeight(), GasPrice: common.MaxGasPrice, GasUsage: gas,
		}
		_ = tx.CalcHashAndSet()
		return tx
	}
	if got := admitVerified(order(1, common.MaxGasUsage)); got != admitted {
		t.Fatalf("an ordinary account was answered %v", got)
	}
	acc := account.GetAccount(sender.ByteValue, 0)
	acc.TransactionDelay = 720
	account.SetAccountForTest(acc)
	if got := admitVerified(order(2, common.MaxGasUsage)); got != refusedPolicyFee {
		t.Fatalf("an escrow account's 13,700 QWD fee was answered %v", got)
	}
	if got := admitVerified(order(3, 30_000)); got != admitted {
		t.Fatalf("an escrow account's transfer at the highest price was answered %v", got)
	}
}
