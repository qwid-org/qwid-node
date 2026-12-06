package blocks

import (
	"errors"
	"math/big"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	vm "github.com/qwid-org/qwid-node/core/evm"
	"github.com/qwid-org/qwid-node/logger"
)

// Audit 2026-12-05 WEB-05 / EVM-01 (RPC side): a contract view run for a
// wallet (RPC GTBL, VIEW) is gas-capped, leaves the shared state as it found
// it, and at most common.RPCViewConcurrency of them run or wait at once.

// countdownRuntime loops n times (26 gas an iteration) and stops:
// PUSH3 n; JUMPDEST; PUSH1 1; SWAP1; SUB; DUP1; PUSH1 4; JUMPI; STOP.
func countdownRuntime(n uint32) []byte {
	return []byte{0x62, byte(n >> 16), byte(n >> 8), byte(n),
		0x5b, 0x60, 0x01, 0x90, 0x03, 0x80, 0x60, 0x04, 0x57, 0x00}
}

func TestRPCViewGasCapped(t *testing.T) {
	if common.RPCViewGasLimit*10 > common.MaxGasUsage {
		t.Fatalf("RPCViewGasLimit %d is not far below MaxGasUsage %d", common.RPCViewGasLimit, common.MaxGasUsage)
	}
	sender := evmTestSender(t)
	// About 2.1M gas: within MaxGasUsage, beyond RPCViewGasLimit.
	addr := evm05Deploy(t, sender, countdownRuntime(80_000), 1)
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 10}}}

	// As a transaction with MaxGasUsage the loop completes, above the RPC limit.
	call := evmDeployTx(sender, []byte{0}, common.MaxGasUsage, 3)
	call.TxData.Recipient = addr
	_, _, _, left, err := EvaluateSC(call, bl)
	if err != nil {
		t.Fatalf("a 2.1M-gas loop failed with MaxGasUsage: %v", err)
	}
	if used := uint64(common.MaxGasUsage) - left; used <= uint64(common.RPCViewGasLimit) {
		t.Fatalf("the loop used %d gas, the test needs more than RPCViewGasLimit", used)
	}
	// Block application's implicit view stops at ImplicitViewGas (stage 2D).
	if _, used, err := implicitView(addr, nil, bl); !errors.Is(err, vm.ErrOutOfGas) || used != uint64(common.ImplicitViewGas) {
		t.Fatalf("an implicit view of a 2.1M-gas loop: used %d, %v; want out of gas at ImplicitViewGas", used, err)
	}

	_, _, _, _, left, err = GetViewFunctionReturnsRPC(addr, nil, bl)
	if !errors.Is(err, vm.ErrOutOfGas) {
		t.Fatalf("an RPC view of a 2.1M-gas loop returned %v, want out of gas at RPCViewGasLimit", err)
	}
	if left != 0 {
		t.Fatalf("an RPC view out of gas reports %d gas left", left)
	}

	// An endless loop stops at the RPC limit too.
	loop := evm05Deploy(t, sender, []byte{0x5b, 0x60, 0x00, 0x56}, 2) // JUMPDEST PUSH1 0 JUMP
	if _, _, _, _, _, err = GetViewFunctionReturnsRPC(loop, nil, bl); !errors.Is(err, vm.ErrOutOfGas) {
		t.Fatalf("an RPC view of an endless loop returned %v, want out of gas", err)
	}
}

// precompileCallRuntime CALLs the identity precompile (0x04) with zero value
// and stops: in a view this used to create account 0x04 in the EVM state,
// which the state root covers (EVM-01).
var precompileCallRuntime = []byte{
	0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0x60, 0x00, // ret size/offset, args size/offset
	0x60, 0x00, 0x60, 0x04, 0x5a, 0xf1, // value 0, address 4, GAS, CALL
	0x50, 0x00, // POP STOP
}

func TestRPCViewLeavesStateRootUnchanged(t *testing.T) {
	sender := evmTestSender(t)
	// A child that writes a slot, and the viewed contract: it CALLs the
	// identity precompile (EVM-01) and then the child, so the view attempts
	// an SSTORE - refused under the static call - which run as a
	// transaction changes the state root (fix round 1, M-test).
	child := evm05Deploy(t, sender, []byte{0x60, 0x01, 0x60, 0x00, 0x55, 0x00}, 1)       // PUSH1 1 PUSH1 0 SSTORE STOP
	runtime := append([]byte{}, precompileCallRuntime[:len(precompileCallRuntime)-1]...) // without the final STOP
	runtime = append(runtime, 0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0x73)
	runtime = append(runtime, child.GetBytes()...)
	runtime = append(runtime, 0x5a, 0xf1, 0x50, 0x00) // GAS CALL POP STOP
	addr := evm05Deploy(t, sender, runtime, 2)
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 10}}}
	var precompile common.Address
	precompile.ByteValue[common.AddressLength-1] = 0x04

	before, err := ComputeStateRoot(10)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, _, err := GetViewFunctionReturnsRPC(addr, nil, bl); err != nil {
		t.Fatalf("the RPC view failed: %v", err)
	}
	after, err := ComputeStateRoot(10)
	if err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Fatalf("an RPC view changed the state root: %x -> %x", before, after)
	}
	StateMutex.Lock()
	created := State.Exist(precompile)
	logs, refund := len(State.GetLogs()), State.GetRefund()
	warm := State.AddressInAccessList(addr) || State.AddressInAccessList(precompile)
	journal := State.Snapshot()
	StateMutex.Unlock()
	if created {
		t.Fatal("an RPC view left the precompile's account in the EVM state")
	}
	if logs != 0 || refund != 0 || warm || journal != 0 {
		t.Fatalf("an RPC view left transient state: logs %d refund %d warm %v journal %d", logs, refund, warm, journal)
	}

	// The implicit view of block execution is reverted the same way (stage
	// 2D, C7).
	if _, _, err := implicitView(addr, nil, bl); err != nil {
		t.Fatal(err)
	}
	if again, _ := ComputeStateRoot(10); again != before {
		t.Fatal("an implicit view changed the state root")
	}

	// The same code run as a transaction writes the child's slot and
	// changes the state root, so the root checks above are not vacuous.
	call := evmDeployTx(sender, []byte{0}, 200_000, 3)
	call.TxData.Recipient = addr
	if _, _, _, _, err := EvaluateSC(call, bl); err != nil {
		t.Fatal(err)
	}
	if touched, _ := ComputeStateRoot(10); touched == before {
		t.Fatal("the test contract does not touch the state; the view checks prove nothing")
	}
}

func TestRPCViewRefusesWhenBusy(t *testing.T) {
	sender := evmTestSender(t)
	addr := evm05Deploy(t, sender, []byte{0x00}, 1) // STOP
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 10}}}

	// Block application holds the state: the first views take their slots
	// and wait for it.
	StateMutex.Lock()
	locked := true
	defer func() {
		if locked {
			StateMutex.Unlock()
		}
	}()
	waiting := make(chan error, common.RPCViewConcurrency)
	for i := 0; i < common.RPCViewConcurrency; i++ {
		go func() {
			_, _, _, _, _, err := GetViewFunctionReturnsRPC(addr, nil, bl)
			waiting <- err
		}()
	}
	deadline := time.Now().Add(5 * time.Second)
	for RPCViewsInFlight() < common.RPCViewConcurrency {
		if time.Now().After(deadline) {
			t.Fatalf("%d views in flight, want %d", RPCViewsInFlight(), common.RPCViewConcurrency)
		}
		time.Sleep(time.Millisecond)
	}

	// One more is refused at once, without waiting for the state.
	refused := make(chan error, 1)
	go func() {
		_, _, _, _, _, err := GetViewFunctionReturnsRPC(addr, nil, bl)
		refused <- err
	}()
	select {
	case err := <-refused:
		if !errors.Is(err, ErrRPCViewBusy) {
			t.Fatalf("a view beyond the limit returned %v, want ErrRPCViewBusy", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a view beyond the limit waited instead of being refused")
	}

	StateMutex.Unlock()
	locked = false
	for i := 0; i < common.RPCViewConcurrency; i++ {
		if err := <-waiting; err != nil {
			t.Fatalf("a view within the limit failed: %v", err)
		}
	}
	if n := RPCViewsInFlight(); n != 0 {
		t.Fatalf("%d view slots still taken after the views ended", n)
	}
	if _, _, _, _, _, err := GetViewFunctionReturnsRPC(addr, nil, bl); err != nil {
		t.Fatalf("a view after the others ended failed: %v", err)
	}
}

// The token template's views (smartContracts/contract.sol, the same source
// the web UI offers; the website's differs only in its constants) fit the RPC
// gas limit with a wide margin.
func TestTokenTemplateViewsFitRPCGasLimit(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	initNativeAccountsBlocks()
	InitStateDB()
	var minter common.Address
	minter.ByteValue[0] = 0x60
	account.SetBalance(minter.ByteValue, 1_000_000)

	machine := newTestEVM(minter)
	State.ResetTransient()
	_, token, _, err := machine.Create(vm.AccountRef(minter), loadContractBin(t),
		uint64(common.MaxGasUsage)*10, big.NewInt(0), 0)
	if err != nil {
		t.Fatalf("deployment failed: %v", err)
	}
	mint := append(append(common.Hex2Bytes("6b386df6"), addressArg(minter)...), int64Arg(1_000)...)
	if _, _, err := machine.Call(vm.AccountRef(minter), token, mint, uint64(common.MaxGasUsage), big.NewInt(0)); err != nil {
		t.Fatalf("mint: %v", err)
	}
	State.ResetTransient()

	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 10}}}
	views := map[string][]byte{
		"balanceOf": append(append([]byte{}, common.SelectorBalanceOf...), addressArg(minter)...),
		"balances":  append(common.Hex2Bytes("27e235e3"), addressArg(minter)...),
		"name":      common.SelectorName,
		"symbol":    common.SelectorSymbol,
		"decimals":  common.SelectorDecimals,
		"minter":    common.Hex2Bytes("07546172"),
	}
	for name, input := range views {
		_, _, ret, _, left, err := GetViewFunctionReturnsRPC(token, input, bl)
		if err != nil {
			t.Fatalf("%s failed under the RPC gas limit: %v", name, err)
		}
		used := uint64(common.RPCViewGasLimit) - left
		t.Logf("%s: %d gas", name, used)
		if used > uint64(common.RPCViewGasLimit)/20 {
			t.Errorf("%s used %d gas, more than 5%% of RPCViewGasLimit", name, used)
		}
		if name == "balanceOf" && wordToInt64(ret) != 1_000 {
			t.Errorf("balanceOf = %d, want 1000", wordToInt64(ret))
		}
	}
}
