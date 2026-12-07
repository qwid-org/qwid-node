package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// deployRuntime wraps runtime in init code that returns it.
func deployRuntime(runtime []byte) []byte {
	return append([]byte{0x60, byte(len(runtime)), 0x60, 0x0c, 0x60, 0x00, 0x39, 0x60, byte(len(runtime)), 0x60, 0x00, 0xf3}, runtime...)
}

// S6-06: a constructor that reverts leaves no account behind, so its address
// is not burnt at nonce 1.
func TestFailedConstructorLeavesNoAccount(t *testing.T) {
	sender := evmTestSender(t)
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 10}}}
	// init: PUSH1 1 PUSH1 0 SSTORE PUSH1 0 PUSH1 0 REVERT
	initCode := []byte{0x60, 0x01, 0x60, 0x00, 0x55, 0x60, 0x00, 0x60, 0x00, 0xfd}
	_, _, addr, _, err := EvaluateSC(evmDeployTx(sender, initCode, 100000, 4), bl)
	if err == nil {
		t.Fatal("a reverting constructor succeeded")
	}
	StateMutex.Lock()
	defer StateMutex.Unlock()
	if State.GetNonce(addr) != 0 {
		t.Fatal("the failed constructor's address kept a nonce")
	}
	if State.Exist(addr) {
		t.Fatal("the failed constructor's address kept an account")
	}
	if State.GetState(addr, common.Hash{}) != (common.Hash{}) {
		t.Fatal("the failed constructor's storage write survived")
	}
}

// S6-06, stage 2D (EIP-6780): SELFDESTRUCT ends only a contract created in
// the same transaction - a constructor that self-destructs leaves no code,
// nonce or record. A contract from an earlier transaction keeps its code
// (TestSelfDestructKeepsOlderContract).
func TestSelfDestructRemovesTheContract(t *testing.T) {
	sender := evmTestSender(t)
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 10}}}
	// init: PUSH1 1 PUSH1 0 SSTORE CALLER SELFDESTRUCT
	_, _, addr, _, err := EvaluateSC(evmDeployTx(sender, []byte{0x60, 0x01, 0x60, 0x00, 0x55, 0x33, 0xff}, 100000, 5), bl)
	if err != nil {
		t.Fatalf("deploy: %v", err)
	}
	StateMutex.Lock()
	defer StateMutex.Unlock()
	if len(State.GetCode(addr)) != 0 || State.GetNonce(addr) != 0 || State.Exist(addr) {
		t.Fatal("a contract self-destructed in its creating transaction left code, a nonce or a record")
	}
	if State.GetState(addr, common.Hash{}) != (common.Hash{}) {
		t.Fatal("a contract self-destructed in its creating transaction left storage")
	}
}
