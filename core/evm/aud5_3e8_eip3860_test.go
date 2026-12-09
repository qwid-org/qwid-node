package vm

import (
	"errors"
	"math/big"
	"reflect"
	"testing"

	"github.com/holiman/uint256"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/params"
)

// Stage 3E task 8 (EVM-09): EIP-3860 is a consensus rule of this chain from
// height 0, outside IsShanghai (which stays false): initcode longer than
// params.MaxInitCodeSize halts CREATE/CREATE2 exceptionally, and initcode
// costs params.InitCodeWordGas per 32-byte word.

// createFactory is code that runs CREATE (or CREATE2 with salt 7) over size
// zero bytes of memory - initcode of STOPs, which deploys empty code - and
// stores the result in slot 0.
func createFactory(size int, create2 bool) []byte {
	sizePush := []byte{0x62, byte(size >> 16), byte(size >> 8), byte(size)} // PUSH3 size
	var code []byte
	if create2 {
		code = append(code, 0x60, 0x07) // PUSH1 salt
	}
	code = append(code, sizePush...)
	code = append(code, 0x60, 0x00, 0x60, 0x00) // PUSH1 offset 0, PUSH1 value 0
	if create2 {
		code = append(code, byte(CREATE2))
	} else {
		code = append(code, byte(CREATE))
	}
	return append(code, 0x60, 0x00, 0x55, 0x00) // PUSH1 0 SSTORE STOP
}

func eip3860EVM(t *testing.T) (*EVM, *stateDB.StateAccount) {
	t.Helper()
	sa := stateDB.CreateStateDB()
	blockCtx := BlockContext{
		CanTransfer: func(StateDB, common.Address, *big.Int) bool { return true },
		Transfer:    func(StateDB, common.Address, common.Address, *big.Int) {},
		BlockNumber: big.NewInt(10),
		Time:        big.NewInt(1),
		Difficulty:  big.NewInt(0),
		BaseFee:     big.NewInt(0),
		Random:      &common.Hash{},
		GasLimit:    30_000_000,
	}
	evm := NewEVM(blockCtx, TxContext{GasPrice: big.NewInt(0)}, &sa, params.AllEthashProtocolChanges, Config{})
	if evm.chainRules.IsShanghai {
		t.Fatal("the chain's rules report Shanghai; EIP-3860 must hold without it")
	}
	return evm, &sa
}

func runFactory(t *testing.T, size int, create2 bool) (leftOver uint64, err error, created common.Hash) {
	t.Helper()
	evm, sa := eip3860EVM(t)
	var caller, factory common.Address
	caller.ByteValue[19] = 0x01
	factory.ByteValue[19] = 0xFA
	sa.SetCode(factory, createFactory(size, create2))
	sa.PrepareAccessList(caller, &factory, nil, nil)
	_, leftOver, err = evm.Call(AccountRef(caller), factory, nil, 10_000_000, big.NewInt(0))
	return leftOver, err, sa.GetState(factory, common.Hash{})
}

func TestEIP3860WiredWithoutShanghai(t *testing.T) {
	if params.MaxInitCodeSize != 49_152 || 2*params.MaxCodeSize != 49_152 || params.InitCodeWordGas != 2 {
		t.Fatalf("constants: MaxInitCodeSize %d, InitCodeWordGas %d", params.MaxInitCodeSize, params.InitCodeWordGas)
	}
	evm, _ := eip3860EVM(t)
	same := func(a, b any) bool { return reflect.ValueOf(a).Pointer() == reflect.ValueOf(b).Pointer() }
	for name, jt := range map[string]*JumpTable{"interpreter": evm.interpreter.cfg.JumpTable, "generic": &mergeInstructionSet} {
		if !same(jt[CREATE].dynamicGas, gasCreateEip3860) {
			t.Errorf("%s jump table: CREATE is not priced by gasCreateEip3860", name)
		}
		if !same(jt[CREATE2].dynamicGas, gasCreate2Eip3860) {
			t.Errorf("%s jump table: CREATE2 is not priced by gasCreate2Eip3860", name)
		}
	}

	for _, create2 := range []bool{false, true} {
		op := "CREATE"
		if create2 {
			op = "CREATE2"
		}
		leftOver, err, created := runFactory(t, params.MaxInitCodeSize+1, create2)
		if !errors.Is(err, ErrMaxInitCodeSizeExceeded) {
			t.Fatalf("%s of %d bytes of initcode: err %v, want ErrMaxInitCodeSizeExceeded", op, params.MaxInitCodeSize+1, err)
		}
		if leftOver != 0 {
			t.Fatalf("%s of oversized initcode left %d gas; an exceptional halt consumes all", op, leftOver)
		}
		if created != (common.Hash{}) {
			t.Fatalf("%s of oversized initcode created a contract", op)
		}

		leftOver, err, created = runFactory(t, params.MaxInitCodeSize, create2)
		if err != nil || leftOver == 0 {
			t.Fatalf("%s of exactly %d bytes of initcode: err %v, gas left %d", op, params.MaxInitCodeSize, err, leftOver)
		}
		if created == (common.Hash{}) {
			t.Fatalf("%s of exactly %d bytes of initcode created nothing", op, params.MaxInitCodeSize)
		}
	}
}

// gasOf prices op with initcode of size bytes on fresh memory.
func gasOf(t *testing.T, f gasFunc, size uint64, create2 bool) uint64 {
	t.Helper()
	stack := newstack()
	if create2 {
		stack.push(new(uint256.Int)) // salt
	}
	stack.push(new(uint256.Int).SetUint64(size)) // size
	stack.push(new(uint256.Int))                 // offset
	stack.push(new(uint256.Int))                 // value
	memSize := toWordSize(size) * 32
	g, err := f(nil, nil, stack, NewMemory(), memSize)
	if err != nil {
		t.Fatalf("pricing %d bytes: %v", size, err)
	}
	return g
}

func TestInitCodeWordGas(t *testing.T) {
	for _, c := range []struct {
		size  uint64
		words uint64
	}{{1, 1}, {32, 1}, {33, 2}} {
		memGas, err := memoryGasCost(NewMemory(), toWordSize(c.size)*32)
		if err != nil {
			t.Fatal(err)
		}
		// Before 3E: CREATE priced memory only, CREATE2 memory + Keccak words.
		if got, want := gasOf(t, gasCreateEip3860, c.size, false), memGas+params.InitCodeWordGas*c.words; got != want {
			t.Errorf("CREATE of %d bytes: %d gas, want %d (today's %d + %d)", c.size, got, want, memGas, 2*c.words)
		}
		todayCreate2 := memGas + params.Keccak256WordGas*c.words
		if got, want := gasOf(t, gasCreate2Eip3860, c.size, true), todayCreate2+params.InitCodeWordGas*c.words; got != want {
			t.Errorf("CREATE2 of %d bytes: %d gas, want %d (today's %d + %d)", c.size, got, want, todayCreate2, 2*c.words)
		}
	}
	// Above the limit both refuse with the EIP-3860 error.
	for _, create2 := range []bool{false, true} {
		f := gasCreateEip3860
		if create2 {
			f = gasCreate2Eip3860
		}
		stack := newstack()
		if create2 {
			stack.push(new(uint256.Int))
		}
		stack.push(new(uint256.Int).SetUint64(params.MaxInitCodeSize + 1))
		stack.push(new(uint256.Int))
		stack.push(new(uint256.Int))
		if _, err := f(nil, nil, stack, NewMemory(), toWordSize(params.MaxInitCodeSize+1)*32); !errors.Is(err, ErrMaxInitCodeSizeExceeded) {
			t.Errorf("create2=%v of %d bytes: err %v, want ErrMaxInitCodeSizeExceeded", create2, params.MaxInitCodeSize+1, err)
		}
	}
}
