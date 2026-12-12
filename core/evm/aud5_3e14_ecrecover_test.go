package vm

import (
	"errors"
	"math/big"
	"testing"

	gethcrypto "github.com/ethereum/go-ethereum/crypto"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/params"
)

// Stage 3E task 14 (design section 14, owner decision 2026-12-07): the
// ECRECOVER precompile at 0x01 FAILS for every input, in every instruction
// set. It used to succeed with an empty return, so Solidity's ecrecover
// yielded address(0) for any signature. As any failing precompile, the call
// returns 0 and consumes the gas forwarded to it; RequiredGas stays 3,000.

// ethereumEcrecoverInput is a VALID Ethereum ecrecover input (hash, v, r, s)
// made with a fixed secp256k1 key, and the address it recovers to.
func ethereumEcrecoverInput(t testing.TB) ([]byte, []byte) {
	t.Helper()
	key, err := gethcrypto.ToECDSA(common.LeftPadBytes([]byte{0x14}, 32))
	if err != nil {
		t.Fatal(err)
	}
	hash := gethcrypto.Keccak256([]byte("QWID stage 3E task 14"))
	sig, err := gethcrypto.Sign(hash, key) // r ‖ s ‖ v (v in 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := gethcrypto.Ecrecover(hash, sig)
	if err != nil {
		t.Fatalf("the signature does not recover: %v", err)
	}
	in := append([]byte{}, hash...)
	in = append(in, common.LeftPadBytes([]byte{sig[64] + 27}, 32)...)
	in = append(in, sig[:64]...)
	return in, gethcrypto.Keccak256(pub[1:])[12:]
}

func TestEcrecoverFailsInEveryInstructionSet(t *testing.T) {
	in, _ := ethereumEcrecoverInput(t)
	at := common.BytesToVMAddress([]byte{1})
	for name, set := range map[string]map[common.Address]PrecompiledContract{
		"Homestead": PrecompiledContractsHomestead, "Byzantium": PrecompiledContractsByzantium,
		"Istanbul": PrecompiledContractsIstanbul, "Berlin": PrecompiledContractsBerlin,
	} {
		pc := set[at]
		if pc == nil {
			t.Fatalf("%s: no precompile at 0x01", name)
		}
		if g := pc.RequiredGas(in); g != 3000 || params.EcrecoverGas != 3000 {
			t.Errorf("%s: ecrecover costs %d, want 3,000", name, g)
		}
		out, err := pc.Run(in)
		if !errors.Is(err, ErrEcrecoverUnavailable) || len(out) != 0 {
			t.Errorf("%s: ecrecover returned (%x, %v), want no output and ErrEcrecoverUnavailable", name, out, err)
		}
		if _, left, err := RunPrecompiledContract(pc, in, 10_000); !errors.Is(err, ErrPrecompileFailed) || left != 7_000 {
			t.Errorf("%s: RunPrecompiledContract gave (left %d, %v), want ErrPrecompileFailed", name, left, err)
		}
	}
	if ErrEcrecoverUnavailable.Error() != "ecrecover is not available on this chain" {
		t.Fatalf("error text %q", ErrEcrecoverUnavailable)
	}
}

// ecrecoverCaller copies 128 bytes of calldata to memory, STATICCALLs 0x01
// with 10,000 gas and stores the success flag (slot 0), the gas the call
// took as seen by GAS before and after it (slot 1) and RETURNDATASIZE (slot 2).
var ecrecoverCaller = []byte{
	0x60, 0xa0, 0x60, 0x00, 0x60, 0x00, 0x37, // CALLDATACOPY(0, 0, 160): memory to 160 bytes before the call
	0x5a,                                                       // GAS -> g0
	0x60, 0x20, 0x60, 0x80, 0x60, 0x80, 0x60, 0x00, 0x60, 0x01, // retSize 32, retOff 128, argsSize 128, argsOff 0, address 1
	0x61, 0x27, 0x10, // PUSH2 10000 (the gas forwarded)
	0xfa,                   // STATICCALL -> flag
	0x5a,                   // GAS -> g1
	0x90, 0x60, 0x00, 0x55, // SWAP1, slot 0 = flag
	0x90, 0x03, 0x60, 0x01, 0x55, // slot 1 = g0 - g1
	0x3d, 0x60, 0x02, 0x55, // slot 2 = RETURNDATASIZE
	0x00,
}

func TestEcrecoverCallFails(t *testing.T) {
	in, _ := ethereumEcrecoverInput(t)
	evm, sa := eip3860EVM(t)
	var caller, contract common.Address
	caller.ByteValue[19] = 0x01
	caller.ByteValue[0] = 0xCA
	contract.ByteValue[19] = 0xEC
	contract.ByteValue[0] = 0xCA
	sa.SetCode(contract, ecrecoverCaller)
	sa.PrepareAccessList(caller, &contract, ActivePrecompiles(evm.chainRules), nil)
	if _, _, err := evm.Call(AccountRef(caller), contract, in, 1_000_000, big.NewInt(0)); err != nil {
		t.Fatalf("the calling contract failed: %v", err)
	}
	slot := func(n byte) *big.Int {
		return new(big.Int).SetBytes(sa.GetState(contract, common.BytesToHash([]byte{n})).GetBytes())
	}
	if f := slot(0); f.Sign() != 0 {
		t.Fatalf("STATICCALL to ecrecover pushed %v, want 0 (failure)", f)
	}
	if n := slot(2); n.Sign() != 0 {
		t.Fatalf("RETURNDATASIZE after ecrecover is %v, want 0", n)
	}
	// Between the two GAS readings: 6 pushes (18), STATICCALL to a warm
	// address (100) with no memory growth, the 10,000 forwarded and all
	// consumed, and the second GAS (2). A succeeding call would return 7,000.
	if g := slot(1); g.Uint64() != 18+100+10_000+2 {
		t.Fatalf("the call took %v gas, want 10,120 (the forwarded 10,000 consumed)", g)
	}
}

func TestCallRequiresTransferableBalance(t *testing.T) {
	evm, _ := eip3860EVM(t)
	evm.Context.CanTransfer = func(StateDB, common.Address, *big.Int) bool { return false }
	evm.Context.Transfer = func(StateDB, common.Address, common.Address, *big.Int) {
		t.Fatal("transfer after refused balance check")
	}
	_, left, err := evm.Call(AccountRef(common.Address{}), common.Address{}, nil, 50_000, big.NewInt(1))
	if err != ErrInsufficientBalance || left != 50_000 {
		t.Fatalf("gas %d, error %v", left, err)
	}
}

// LEDGER-04: the value checks of CALLCODE and CREATE, at the top level and
// nested in a running contract. The caller holds no balance: a value
// transfer is refused before anything moves - the gas comes back, no value
// is transferred, a nested CALLCODE or CREATE pushes 0 and the caller goes on,
// and a refused CREATE does not bump the creator's nonce.
func TestCallCodeAndCreateRequireTransferableBalance(t *testing.T) {
	evm, sa := eip3860EVM(t)
	evm.Context.CanTransfer = func(_ StateDB, _ common.Address, v *big.Int) bool { return v.Sign() == 0 }
	evm.Context.Transfer = func(_ StateDB, _, _ common.Address, v *big.Int) {
		if v.Sign() != 0 {
			t.Fatal("a value moved after the balance check refused it")
		}
	}
	var caller, contract, target common.Address
	caller.ByteValue[19] = 0x01
	contract.ByteValue[19] = 0xCC
	target.ByteValue[19] = 0xAA

	if _, left, err := evm.CallCode(AccountRef(caller), target, nil, 50_000, big.NewInt(1)); err != ErrInsufficientBalance || left != 50_000 {
		t.Fatalf("CALLCODE: gas %d, error %v", left, err)
	}
	if _, _, left, err := evm.Create(AccountRef(caller), nil, 50_000, big.NewInt(1), 0); err != ErrInsufficientBalance || left != 50_000 {
		t.Fatalf("CREATE: gas %d, error %v", left, err)
	}

	sa.SetCode(contract, []byte{
		0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0x60, 0x00, // retSize, retOffset, argsSize, argsOffset 0
		0x60, 0x01, 0x60, 0xaa, 0x61, 0x27, 0x10, // value 1, address 0xaa, gas 10,000
		0xf2,             // CALLCODE -> flag
		0x60, 0x00, 0x55, // slot 0 = flag
		0x60, 0x00, 0x60, 0x00, 0x60, 0x01, // size 0, offset 0, value 1
		0xf0,             // CREATE -> address or 0
		0x60, 0x01, 0x55, // slot 1 = it
		0x00,
	})
	slotKey := func(n byte) common.Hash { return common.BytesToHash([]byte{n}) }
	sa.SetState(contract, slotKey(0), common.BytesToHash([]byte{0xff}))
	sa.SetState(contract, slotKey(1), common.BytesToHash([]byte{0xff}))
	sa.PrepareAccessList(caller, &contract, ActivePrecompiles(evm.chainRules), nil)
	if _, _, err := evm.Call(AccountRef(caller), contract, nil, 1_000_000, big.NewInt(0)); err != nil {
		t.Fatalf("the calling contract failed: %v", err)
	}
	for n, what := range map[byte]string{0: "CALLCODE", 1: "CREATE"} {
		if v := new(big.Int).SetBytes(sa.GetState(contract, slotKey(n)).GetBytes()); v.Sign() != 0 {
			t.Errorf("nested %s with value from an empty balance pushed %v, want 0", what, v)
		}
	}
	if n := sa.GetNonce(contract); n != 0 {
		t.Fatalf("a refused nested CREATE left the creator's nonce at %d", n)
	}
}
