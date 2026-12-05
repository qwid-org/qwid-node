package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// AUD5-EVM-04: a token whose name or symbol is not UTF-8 must give the same
// state root before and after its EVM snapshot is stored and reloaded.
func TestStateRootStableAcrossEVMReload(t *testing.T) {
	sender := evmTestSender(t)
	addr := vDeployForEVM04(t, sender)
	StateMutex.Lock()
	State.RegisterNewToken(addr, "\xff\xfeabc", string([]byte{'a', 'b', 0xe2, 0x82}), 8)
	StateMutex.Unlock()
	r1, err := ComputeStateRoot(10)
	if err != nil {
		t.Fatal(err)
	}
	StateMutex.Lock()
	if err := State.Store(10); err != nil {
		StateMutex.Unlock()
		t.Fatal(err)
	}
	if err := State.Load(10); err != nil {
		StateMutex.Unlock()
		t.Fatal(err)
	}
	StateMutex.Unlock()
	r2, err := ComputeStateRoot(10)
	if err != nil {
		t.Fatal(err)
	}
	if r1 != r2 {
		t.Fatalf("state root changed across Store/Load: %x -> %x", r1[:8], r2[:8])
	}
}

func vDeployForEVM04(t *testing.T, sender common.Address) common.Address {
	t.Helper()
	runtime := []byte{0x00}
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 10}}}
	initCode := append([]byte{0x60, byte(len(runtime)), 0x60, 0x0c, 0x60, 0x00, 0x39, 0x60, byte(len(runtime)), 0x60, 0x00, 0xf3}, runtime...)
	_, _, addr, _, err := EvaluateSC(evmDeployTx(sender, initCode, 1_000_000, 1), bl)
	if err != nil {
		t.Fatalf("deploy: %v", err)
	}
	return addr
}
