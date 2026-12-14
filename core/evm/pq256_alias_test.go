//go:build qwid256

package vm

import (
	"math/big"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/params"
)

func TestPQ256SolidityCallerAndOrigin(t *testing.T) {
	var id common.Address
	id.ByteValue[0] = 0x81
	id.Primary = true
	alias := [20]byte{0xfe, 0x11}
	table, err := common.ParseEVMAliases(map[string]string{id.GetHex(): "fe11000000000000000000000000000000000000"})
	if err != nil {
		t.Fatal(err)
	}
	common.SetGenesisEVMAliases(table)
	t.Cleanup(func() { common.SetGenesisEVMAliases(nil) })
	machine := NewEVM(BlockContext{BlockNumber: big.NewInt(1)}, TxContext{Origin: id}, nil, params.AllEthashProtocolChanges, Config{})
	stack := newstack()
	scope := &ScopeContext{Stack: stack, Contract: &Contract{CallerAddress: id}}
	var pc uint64
	for _, op := range []OpCode{CALLER, ORIGIN} {
		if _, err := GetGenericJumpTable()[op].execute(&pc, machine.interpreter, scope); err != nil {
			t.Fatal(err)
		}
		word := stack.pop()
		if word.Bytes20() != alias || word.BitLen() > 160 {
			t.Fatalf("%v returned %s", op, word.Hex())
		}
	}
}
