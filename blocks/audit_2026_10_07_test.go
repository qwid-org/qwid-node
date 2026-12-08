package blocks

import (
	"errors"
	"math/big"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Audit 2026-10-07 F1-01: SELFDESTRUCT naming the contract itself must not
// destroy its balance (the block supply check would reject the block).
func TestSelfDestructToSelfKeepsSupply(t *testing.T) {
	defer account.TakeWriterForTest()()

	sender := evmTestSender(t)
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 10}}}
	_, _, addr, _, err := EvaluateSC(evmDeployTx(sender, deployRuntime([]byte{0x30, 0xff}), 100000, 1), bl) // ADDRESS SELFDESTRUCT
	if err != nil {
		t.Fatalf("deploy: %v", err)
	}
	before := account.Totals().Balances
	call := evmDeployTx(sender, []byte{0x01}, 100000, 2)
	call.TxData.Recipient = addr
	call.TxData.Amount = 50_000_000
	if _, _, _, _, err := EvaluateSC(call, bl); err != nil {
		t.Fatalf("call: %v", err)
	}
	if after := account.Totals().Balances; after != before {
		t.Fatalf("SELFDESTRUCT(self) destroyed %d base units", before-after)
	}
}

// Audit 2026-10-07 F1-03: a precompile rejecting its input is a failed
// transaction, not a block error - including modexp's operand-size cap.
func TestPrecompileErrorsAreExecutionErrors(t *testing.T) {
	sender := evmTestSender(t)
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 10}}}
	modexpTooLarge := append(append(common.LeftPadBytes([]byte{0x10, 0x00}, 32), // baseLen 4096
		make([]byte, 32)...), make([]byte, 32)...)
	cases := map[byte][]byte{0x05: modexpTooLarge, 0x06: {1}, 0x07: {1}, 0x08: {1}, 0x09: {1}}
	for pc, input := range cases {
		call := evmDeployTx(sender, input, 100000, int64(pc))
		to, _ := common.BytesToAddress(append(make([]byte, 19), pc))
		call.TxData.Recipient = to
		_, _, _, _, err := EvaluateSC(call, bl)
		if err == nil || !isEVMExecutionError(err) {
			t.Fatalf("precompile 0x%02x: err=%v is not treated as a failed transaction", pc, err)
		}
	}
}

// Audit 2026-10-07 F1-02: a DEX order that cannot execute is skipped (fee
// paid); the block stays valid.
func TestUnexecutableDexOrderDoesNotInvalidateBlock(t *testing.T) {
	k := registeredStageBKey(t)
	InitStateDB()
	fund(k.addr)
	last := parentAt(t, 99)
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1, Nonce: 1},
		TxData:  transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(512 + 3), OptData: transactionsDefinition.DexOrderOptData(1000, 0)},
		Height:  99, GasPrice: 1,
	}
	tx.GasUsage = tx.MinGasUsage()
	tx.ContractAddress.ByteValue[19] = 0xEE // no such token
	k.sign(t, &tx)
	blk := childOf(last, pooled(t, tx)...)
	if !EvaluateSmartContracts(&blk, last) {
		t.Fatal("an unexecutable DEX order invalidated the whole block")
	}
}

// Pool hygiene: an execution that moved the native supply - here a bare
// AddBalance, the effect of a VM bug like F1-01 - is reverted and fails as an
// execution error, so the block carrying it stays valid.
func TestSupplyChangingExecutionIsReverted(t *testing.T) {
	defer account.TakeWriterForTest()()

	sender := evmTestSender(t)
	other := testAddress(0x82)
	StateMutex.Lock()
	State.ResetTransient()
	// A supply-neutral move first, then 7 units created out of nothing.
	State.SubBalance(sender, big.NewInt(100))
	State.AddBalance(other, big.NewInt(100))
	if d := State.NativeBalanceDelta(); d != 0 {
		StateMutex.Unlock()
		t.Fatalf("a neutral transfer reports a supply delta of %d", d)
	}
	State.AddBalance(other, big.NewInt(7))
	err := finishExecution()
	StateMutex.Unlock()

	if !errors.Is(err, ErrNativeSupplyChanged) || !isEVMExecutionError(err) {
		t.Fatalf("err = %v, want an ErrNativeSupplyChanged execution error", err)
	}
	if b := account.GetBalance(sender.ByteValue); b != 1_000_000_000 {
		t.Fatalf("sender balance %d after the revert, want 1000000000", b)
	}
	if b := account.GetBalance(other.ByteValue); b != 0 {
		t.Fatalf("recipient balance %d after the revert, want 0", b)
	}
}

// Pool hygiene: a transaction that makes its block invalid leaves the pool
// and cannot come back, so the next block is built without it.
func TestBadTransactionLeavesThePool(t *testing.T) {
	k := registeredStageBKey(t)
	fund(k.addr)
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1, Nonce: 7},
		TxData:  transactionsDefinition.TxData{Recipient: common.EmptyAddress(), OptData: []byte{0x00}},
		Height:  10, GasPrice: 1, GasUsage: 300000,
	}
	k.sign(t, &tx)
	pooled(t, tx)
	if !transactionsPool.PoolsTx.HasTransaction(tx.Hash.GetBytes()) {
		t.Fatal("setup: transaction not in the pool")
	}
	dropBadTransaction(tx, Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 11}}}, errors.New("test"))

	if transactionsPool.PoolsTx.HasTransaction(tx.Hash.GetBytes()) {
		t.Fatal("the transaction is still in the pool")
	}
	if transactionsPool.PoolsTx.AddTransaction(tx, tx.Hash) {
		t.Fatal("the dropped transaction was accepted into the pool again")
	}
	if _, err := transactionsDefinition.LoadFromDBPoolTx(common.BadTransactionDBPrefix[:], tx.Hash.GetBytes()); err != nil {
		t.Fatalf("the dropped transaction is not kept for sync: %v", err)
	}
}

// Audit 2026-10-07 F2-01: a constructor sees the value it was sent
// (CALLVALUE), not 0.
func TestConstructorSeesCallValue(t *testing.T) {
	defer account.TakeWriterForTest()()

	sender := evmTestSender(t)
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 10}}}
	deploy := evmDeployTx(sender, []byte{0x34, 0x60, 0x00, 0x55, 0x00}, 100000, 1) // CALLVALUE PUSH1 0 SSTORE STOP
	deploy.TxData.Amount = 12345
	_, _, addr, _, err := EvaluateSC(deploy, bl)
	if err != nil {
		t.Fatalf("deploy: %v", err)
	}
	StateMutex.Lock()
	got := State.GetState(addr, common.Hash{}).Big().Int64()
	StateMutex.Unlock()
	if got != 12345 {
		t.Fatalf("constructor saw CALLVALUE %d, want 12345", got)
	}
	if b := account.GetBalance(addr.ByteValue); b != 12345 {
		t.Fatalf("contract balance %d, want 12345", b)
	}
}
