package transactionServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Audit 2026-12-05 EVM-05: the pool does not hold a DEX order naming a
// contract that is not a registered token; execution would skip it.
func TestDexOrderForUnregisteredContractRefusedAtAdmission(t *testing.T) {
	sender := admitAddr(0x51)
	withAdmissionState(t, map[common.Address]int64{sender: 1_000_000_000_000})
	blocks.InitStateDB()
	token := admitAddr(0x52)
	order := func(nonce int64) transactionsDefinition.Transaction {
		tx := transactionsDefinition.Transaction{
			TxParam:         transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender, SendingTime: 1, Nonce: nonce},
			TxData:          transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(512 + 3), OptData: common.GetByteInt64(100)},
			ContractAddress: token,
			Height:          common.GetHeight(), GasPrice: 1, GasUsage: 100_000,
		}
		_ = tx.CalcHashAndSet()
		return tx
	}

	if got := admitVerified(order(1)); got != refusedDexToken {
		t.Fatalf("a DEX order naming an unregistered contract was answered %v", got)
	}
	blocks.StateMutex.Lock()
	blocks.State.RegisterNewToken(token, "T", "T", 8)
	blocks.StateMutex.Unlock()
	if got := admitVerified(order(2)); got != admitted {
		t.Fatalf("a DEX order naming a registered token was answered %v", got)
	}
}
