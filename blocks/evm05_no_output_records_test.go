package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/database"
)

// EVM-05: block execution wrote an output-log record ("O0" + tx hash) and a
// code record ("C0" + tx hash) per contract transaction before the block was
// known valid - a block that then failed left them behind - and nothing read
// them. Executing a block writes no such record.
func TestBlockExecutionWritesNoOutputRecords(t *testing.T) {
	k := registeredStageBKey(t)
	InitStateDB()
	fund(k.addr)
	deploy := evmDeployTx(k.addr, deployRuntime([]byte{0x00}), 200000, 1)
	deploy.Height = 99
	k.sign(t, &deploy)
	parent := parentAt(t, 99)
	blk := childOf(parent, pooled(t, deploy)...)
	if !EvaluateSmartContracts(&blk, parent) {
		t.Fatal("block execution failed")
	}
	for _, prefix := range [][]byte{{'O', '0'}, {'C', '0'}} {
		keys, err := database.MainDB.LoadAllKeys(prefix)
		if err != nil {
			t.Fatal(err)
		}
		if len(keys) != 0 {
			t.Fatalf("block execution wrote %d %q record(s) nothing reads", len(keys), prefix)
		}
	}
}
