package transactionServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/keyactions/dextrade"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// A seller holding fewer coins than the tokens it sells is admitted with the
// order the wallets build now; the one they built before, repeating the token
// amount as the transaction's amount, was refused as unpayable.
func TestSellOfMoreTokensThanCoinsAdmitted(t *testing.T) {
	sender, token := admitAddr(0x61), admitAddr(0x62)
	blocks.InitStateDB()
	withAdmissionState(t, map[common.Address]int64{sender: 1_000_000})
	blocks.StateMutex.Lock()
	blocks.State.RegisterNewToken(token, "T", "T", 8, 0)
	err := blocks.State.Persist(blocks.State.Height()+1, nil, nil) // as every applied block does
	blocks.StateMutex.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	const tokens = int64(500_000_000)
	order := func(amount, nonce int64) transactionsDefinition.Transaction {
		tx := transactionsDefinition.Transaction{
			TxParam:         transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender, SendingTime: 1, Nonce: nonce},
			TxData:          dextrade.Data(dextrade.Sell, transactionsDefinition.DexOrderOptData(tokens, 0)),
			ContractAddress: token,
			Height:          common.GetHeight(), GasPrice: 1, GasUsage: 341_600,
		}
		tx.TxData.Amount = amount
		_ = tx.CalcHashAndSet()
		return tx
	}
	if got := admitVerified(order(tokens, 1)); got != refusedUnpayable {
		t.Fatalf("the old order was answered %v, want refusedUnpayable", got)
	}
	if got := admitVerified(order(0, 2)); got != admitted {
		t.Fatalf("a sell of %d token units with 1,000,000 coin units was answered %v", tokens, got)
	}
}
