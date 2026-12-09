package transactionServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/params"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Stage 3E task 8 (EIP-3860): a deployment of more than
// params.MaxInitCodeSize bytes of initcode is wrong in its own bytes - an
// intrinsic failure, charged on gossip and on a bx body; one at the limit
// declaring its floor is admitted to the pool (the rest of the parity test is
// blocks.TestDeploymentAtInitcodeLimitAndFloor).

func initcodeDeployTx(sender common.Address, n int, nonce int64) transactionsDefinition.Transaction {
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender, SendingTime: 1, Nonce: nonce},
		TxData:  transactionsDefinition.TxData{Recipient: common.EmptyAddress(), OptData: make([]byte, n)},
		Height:  common.GetHeight(), GasPrice: 1,
	}
	tx.GasUsage = tx.MinGasUsage()
	return tx
}

func TestOversizedInitcodeIsIntrinsic(t *testing.T) {
	settledHeight(t)
	k := m1NewKey(t)
	m1Fund(t, []common.Address{k.addr})
	k.register(t)

	over := initcodeDeployTx(k.addr, params.MaxInitCodeSize+1, 1)
	k.sign(t, &over)
	if !intrinsicVerifyFailure(over) {
		t.Fatal("a gossiped deployment of oversized initcode is not an intrinsic failure")
	}
	if !intrinsicBodyFailure(over) {
		t.Fatal("a bx body deploying oversized initcode is not an intrinsic failure")
	}
	if err := AdmitLocalTransactions([]transactionsDefinition.Transaction{over}); err == nil {
		t.Fatal("pool admission took a deployment of oversized initcode")
	}

	at := initcodeDeployTx(k.addr, params.MaxInitCodeSize, 2)
	k.sign(t, &at)
	if intrinsicVerifyFailure(at) || intrinsicBodyFailure(at) {
		t.Fatal("a deployment at the initcode limit is judged an intrinsic failure")
	}
	if err := AdmitLocalTransactions([]transactionsDefinition.Transaction{at}); err != nil {
		t.Fatalf("pool admission refused a deployment at the initcode limit declaring its floor: %v", err)
	}
	low := initcodeDeployTx(k.addr, params.MaxInitCodeSize, 3)
	low.GasUsage--
	k.sign(t, &low)
	if err := AdmitLocalTransactions([]transactionsDefinition.Transaction{low}); err == nil {
		t.Fatal("pool admission took a deployment declaring one gas under its floor")
	}
}
