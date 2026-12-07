package blocks

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	vm "github.com/qwid-org/qwid-node/core/evm"
	"github.com/qwid-org/qwid-node/params"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Stage 3E task 8 (EIP-3860, Review Focus 5): a deployment of exactly
// params.MaxInitCodeSize bytes declaring exactly its floor (word gas
// included) is kept by the producer filter, accepted by the block check and
// applied; one byte more, or one gas less, is refused by Verify - so by pool
// admission, the block check and application alike. Pool admission itself
// (admitToPool) is pinned in services/transactionServices.

// initcodeDeploy is a signed deployment of n zero bytes (STOPs: it deploys
// empty code) declaring its floor plus delta.
func initcodeDeploy(t *testing.T, k stageBKey, n int, delta, nonce int64) transactionsDefinition.Transaction {
	t.Helper()
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1, Nonce: nonce},
		TxData:  transactionsDefinition.TxData{Recipient: common.EmptyAddress(), OptData: make([]byte, n)},
		Height:  common.GetHeight(), GasPrice: 1,
	}
	tx.GasUsage = tx.MinGasUsage() + delta
	k.sign(t, &tx)
	return tx
}

func TestDeploymentAtInitcodeLimitAndFloor(t *testing.T) {
	k := registeredStageBKey(t)
	fund(k.addr)
	InitStateDB()

	at := initcodeDeploy(t, k, params.MaxInitCodeSize, 0, 1)
	if want := int64(30_000 + params.MaxInitCodeSize*100 + 2*params.MaxInitCodeSize/32); at.GasUsage != want {
		t.Fatalf("the floor of a %d-byte deployment is %d, want %d", params.MaxInitCodeSize, at.GasUsage, want)
	}
	if !verifyNow(at) {
		t.Fatal("a deployment at the initcode limit declaring its floor does not verify (pool admission)")
	}
	freshMainPool(t, at)
	if kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{at}, common.GetHeight()+1); len(kept) != 1 {
		t.Fatal("the producer filter left out a deployment at the initcode limit")
	}
	last := parentAt(t, common.GetHeight())
	bl := childOf(last, pooled(t, at)...)
	if _, _, err := CheckBlockTransfers(bl, last, nil, true, NoAttestationSettlement(last)); err != nil {
		t.Fatalf("the block check refused a deployment at the initcode limit: %v", err)
	}
	if _, _, err := CheckBlockTransfers(bl, last, nil, false, NoAttestationSettlement(last)); err != nil {
		t.Fatalf("application refused a deployment at the initcode limit: %v", err)
	}
	ok, _, addrs, _, _ := EvaluateSCForBlock(bl)
	if !ok || len(addrs) != 1 {
		t.Fatalf("a deployment at the initcode limit was not executed (ok %v, %d contracts)", ok, len(addrs))
	}

	over := initcodeDeploy(t, k, params.MaxInitCodeSize+1, 0, 2)
	under := initcodeDeploy(t, k, params.MaxInitCodeSize, -1, 3)
	for _, c := range []struct {
		name string
		tx   transactionsDefinition.Transaction
	}{{"one byte over the initcode limit", over}, {"one gas under the floor", under}} {
		if verifyNow(c.tx) {
			t.Fatalf("a deployment %s verifies (pool admission)", c.name)
		}
		freshMainPool(t)
		bl := childOf(last, pooled(t, c.tx)...)
		_, _, checkErr := CheckBlockTransfers(bl, last, nil, true, NoAttestationSettlement(last))
		if checkErr == nil {
			t.Fatalf("the block check accepted a deployment %s", c.name)
		}
		freshMainPool(t)
		bl = childOf(last, pooled(t, c.tx)...)
		_, _, applyErr := CheckBlockTransfers(bl, last, nil, false, NoAttestationSettlement(last))
		if applyErr == nil || applyErr.Error() != checkErr.Error() {
			t.Fatalf("a deployment %s: check and application differ: %v / %v", c.name, checkErr, applyErr)
		}
	}
}

// An over-limit CREATE inside a contract - here a constructor - fails that
// frame (all its gas consumed), never the block: the error is an EVM
// execution failure, and the block carrying it applies.
func TestOversizedInnerCreateFailsTheFrameNotTheBlock(t *testing.T) {
	sender := evmTestSender(t)
	n := params.MaxInitCodeSize + 1
	// PUSH3 n PUSH1 0 PUSH1 0 CREATE STOP
	initCode := []byte{0x62, byte(n >> 16), byte(n >> 8), byte(n), 0x60, 0x00, 0x60, 0x00, 0xf0, 0x00}
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 10}}}
	_, _, _, left, err := EvaluateSC(evmDeployTx(sender, initCode, 1_000_000, 1), bl)
	if !errors.Is(err, vm.ErrMaxInitCodeSizeExceeded) || left != 0 {
		t.Fatalf("an oversized inner CREATE: err %v, gas left %d", err, left)
	}
	if !isEVMExecutionError(err) {
		t.Fatal("an oversized inner CREATE is not an EVM execution failure: it would fail the block")
	}
	blk, _ := ivDeployBlock(t, sender, initCode, 1_000_000)
	if ok, _, _, _, _ := EvaluateSCForBlock(blk); !ok {
		t.Fatal("a block carrying a deployment whose constructor CREATEs oversized initcode failed")
	}
}

// The constructor still runs on the declaration less the view reserve: the
// word gas is in the floor only (design Q14).
func TestDeployGasBudgetUnchanged(t *testing.T) {
	plain := evmDeployTx(testAddress(0x81), make([]byte, 100), 0, 1)
	plain.GasUsage = plain.MinGasUsage()
	if deployGasBudget(plain) != uint64(plain.GasUsage) {
		t.Fatalf("plain deployment: budget %d, declared %d", deployGasBudget(plain), plain.GasUsage)
	}
	tok := evmDeployTx(testAddress(0x81), ivInitCode(ivRuntime(ivTokenCases()), true), 0, 1)
	tok.GasUsage = tok.GasUsageEstimate()
	if want := uint64(tok.GasUsage - tok.ImplicitViewReserve()); deployGasBudget(tok) != want {
		t.Fatalf("token-shaped deployment: budget %d, want declared - reserve %d", deployGasBudget(tok), want)
	}
}
