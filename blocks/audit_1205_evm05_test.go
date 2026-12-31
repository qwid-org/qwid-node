package blocks

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Audit 2026-12-05 EVM-05: a contract whose first storage access is an
// SSTORE panicked the interpreter in views and in the DEX token call
// ("impossible case: address was not present in access list during sstore
// op"), and block application had no recover.

// sstoreFirstRuntime is PUSH1 1 PUSH1 0 SSTORE STOP.
var sstoreFirstRuntime = []byte{0x60, 0x01, 0x60, 0x00, 0x55, 0x00}

// evm05Deploy deploys runtime with a constructor that only returns it.
func evm05Deploy(t *testing.T, sender common.Address, runtime []byte, nonce int64) common.Address {
	t.Helper()
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 10}}}
	initCode := append([]byte{0x60, byte(len(runtime)), 0x60, 0x0c, 0x60, 0x00, 0x39, 0x60, byte(len(runtime)), 0x60, 0x00, 0xf3}, runtime...)
	_, _, addr, _, err := EvaluateSC(evmDeployTx(sender, initCode, 1_000_000, nonce), bl)
	if err != nil {
		t.Fatalf("deploy: %v", err)
	}
	return addr
}

// storeTipBlock stores a block at height h and makes it the tip, so a token
// balance view (GetBalance) has a block to run in.
func storeTipBlock(t *testing.T, h int64) {
	t.Helper()
	sig, err := common.GetSignatureFromBytes([]byte{0, 1, 2, 3}, common.EmptyAddress())
	if err != nil {
		t.Fatal(err)
	}
	bl := Block{
		BaseBlock: BaseBlock{
			BaseHeader: BaseHeader{
				PreviousHash:     common.EmptyHash(),
				DelegatedAccount: common.EmptyAddress(),
				OperatorAccount:  common.EmptyAddress(),
				Height:           h,
				Encryption1:      []byte{},
				Encryption2:      []byte{},
				SignatureMessage: []byte{1},
				Signature:        sig,
			},
			PriceOracleData: []byte{},
			RandOracleData:  []byte{},
		},
		TransactionsHashes: []common.Hash{},
	}
	hash, err := bl.CalcBlockHash()
	if err != nil {
		t.Fatal(err)
	}
	bl.BlockHash = hash
	if err := bl.StoreBlock(); err != nil {
		t.Fatal(err)
	}
	saved := common.GetHeight()
	common.SetHeight(h)
	t.Cleanup(func() { common.SetHeight(saved) })
}

func panicOf(f func()) (p any) {
	defer func() { p = recover() }()
	f()
	return nil
}

func TestViewOnSstoreFirstContractDoesNotPanic(t *testing.T) {
	sender := evmTestSender(t)
	addr := evm05Deploy(t, sender, sstoreFirstRuntime, 1)
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 10}}}

	var viewErr error
	if p := panicOf(func() {
		_, _, viewErr = implicitView(addr, []byte{1, 2, 3, 4}, bl)
	}); p != nil {
		t.Fatalf("a view of a contract whose first storage access is an SSTORE panicked: %v", p)
	}
	// A view is a static call: the write is refused, as an error.
	if viewErr == nil {
		t.Fatal("a view that writes storage returned no error")
	}

	var dexErr error
	if p := panicOf(func() {
		_, _, _, _, dexErr = EvaluateSCDex(addr, sender, []byte{1, 2, 3, 4}, evmDeployTx(sender, nil, 100000, 2), bl)
	}); p != nil {
		t.Fatalf("the DEX token call into a contract whose first storage access is an SSTORE panicked: %v", p)
	}
	if dexErr != nil {
		t.Fatalf("the DEX token call failed: %v", dexErr)
	}
}

// dexBuyOrder is a buy (operation 3) of 100 base units of token.
func dexBuyOrder(sender, token common.Address) transactionsDefinition.Transaction {
	tx := transactionsDefinition.Transaction{
		TxParam:         transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender, Nonce: 7},
		TxData:          transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(512 + 3), Amount: 0, OptData: common.GetByteInt64(100)},
		ContractAddress: token,
		GasPrice:        1, GasUsage: 100_000, Height: 10,
	}
	_ = tx.CalcHashAndSet()
	return tx
}

func TestDexOrderForUnregisteredContractRefused(t *testing.T) {
	defer account.TakeWriterForTest()()

	sender := evmTestSender(t)
	account.AddTransactionsSender(sender.ByteValue, common.Hash{})
	// Not a registered token: its first storage access is an SSTORE, which
	// panicked the token balance view the DEX path made before it looked at
	// the registered-token list.
	addr := evm05Deploy(t, sender, sstoreFirstRuntime, 1)
	storeTipBlock(t, 10)
	tx := dexBuyOrder(sender, addr)

	// The rule pool admission and the producer filter apply.
	if err := DexOrderRefusal(tx); err == nil {
		t.Fatal("a DEX order naming an unregistered contract is not refused")
	}

	// Execution: the order is refused before any token call - the error is
	// the registration one, not a balance view's (or its panic).
	var genErr error
	if p := panicOf(func() { _, _, _, _, _, genErr = GenerateOptDataDEX(tx, 3, 0, Block{}) }); p != nil {
		t.Fatalf("the DEX order panicked: %v", p)
	}
	if genErr == nil || !strings.Contains(genErr.Error(), "no token") {
		t.Fatalf("the DEX order was not refused for its unregistered token first: %v", genErr)
	}

	// The producer filter drops it from the pool.
	savedPool := transactionsPool.PoolsTx
	transactionsPool.PoolsTx = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 0)
	t.Cleanup(func() { transactionsPool.PoolsTx = savedPool })
	if !transactionsPool.PoolsTx.AddTransaction(tx, tx.Hash) {
		t.Fatal("order not pooled")
	}
	if kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{tx}, 10); len(kept) != 0 {
		t.Fatal("the producer filter kept a DEX order naming an unregistered contract")
	}
	if transactionsPool.PoolsTx.TransactionExists(tx.Hash.GetBytes()) {
		t.Fatal("the producer filter left a DEX order naming an unregistered contract in the pool")
	}

	// The block check: application skips such an order (fee paid, no
	// effect) and did so before, so a block carrying one stays valid; it
	// must now skip it without a token call.
	// A stored transaction decodes only with a signature of the scheme's
	// length; application does not verify it.
	sig, err := common.GetSignatureFromBytes(make([]byte, common.SignatureLength()), sender)
	if err != nil {
		t.Fatal(err)
	}
	tx.Signature = sig
	if err := tx.StoreToDBPoolTx(common.TransactionPoolHashesDBPrefix[:]); err != nil {
		t.Fatal(err)
	}
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 11}}, TransactionsHashes: []common.Hash{tx.Hash}}
	before := account.GetBalance(sender.ByteValue)
	var ok bool
	if p := panicOf(func() { ok, _, _, _, _ = EvaluateSCForBlock(bl) }); p != nil {
		t.Fatalf("applying a block with the DEX order panicked: %v", p)
	}
	if !ok {
		t.Fatal("a block carrying a DEX order for an unregistered contract became invalid; it is skipped")
	}
	if after := account.GetBalance(sender.ByteValue); after != before {
		t.Fatalf("the skipped order moved coins: %d -> %d", before, after)
	}

	// Once the contract is a registered token, the order is not refused.
	StateMutex.Lock()
	State.RegisterNewToken(addr, "T", "T", 8, 0)
	StateMutex.Unlock()
	if err := PersistState(10); err != nil { // as every applied block does
		t.Fatal(err)
	}
	if err := DexOrderRefusal(tx); err != nil {
		t.Fatalf("a DEX order naming a registered token is refused: %v", err)
	}
}

// A panic inside block application is the function's error, so the callers'
// failure path (a reset to the parent state) runs, instead of unwinding past
// it with the block half applied. A nil block forces one at the first read.
func TestPanicInBlockApplicationBecomesError(t *testing.T) {
	var err error
	if p := panicOf(func() { err = CheckBlockAndTransferFunds(nil, Block{}, nil, false) }); p != nil {
		t.Fatalf("a panic escaped block application: %v", p)
	}
	if err == nil || !strings.Contains(err.Error(), "panic") {
		t.Fatalf("a panic in block application did not become its error: %v", err)
	}
}

// Views and the DEX token call warm their callee, as EvaluateSC does: a
// contract reading its own balance pays the warm access (ADDRESS 2 + BALANCE
// 100), not the cold one (2600).
func TestViewAndDexCallWarmTheirCallee(t *testing.T) {
	sender := evmTestSender(t)
	addr := evm05Deploy(t, sender, []byte{0x30, 0x31, 0x00}, 1) // ADDRESS BALANCE STOP
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 10}}}
	const warmUse = 2 + 100

	_, used, err := implicitView(addr, nil, bl)
	if err != nil {
		t.Fatal(err)
	}
	if used != warmUse {
		t.Fatalf("a view used %d gas, want %d with its contract warm", used, warmUse)
	}
	_, _, _, left, err := EvaluateSCDex(addr, sender, nil, evmDeployTx(sender, nil, 100000, 2), bl)
	if err != nil {
		t.Fatal(err)
	}
	if used := uint64(common.DexTokenCallGas) - left; used != warmUse {
		t.Fatalf("the DEX token call used %d gas, want %d with its token warm", used, warmUse)
	}
}
