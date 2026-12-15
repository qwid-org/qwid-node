package blocks

import (
	"bytes"
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

// Audit 2026-12-15, low 1: BLOCKHASH answered zero when the block index
// could not be read, so a node with a failing disk executed a contract on
// another input than its peers and computed another state. Zero is the
// instruction's answer only outside its range; inside it an unreadable hash
// is a local storage fault - no verdict, nothing persisted, nobody charged.

// PUSH1 9 BLOCKHASH PUSH1 0 MSTORE PUSH1 32 PUSH1 0 RETURN
var blockhashOf9 = []byte{0x60, 0x09, 0x40, 0x60, 0x00, 0x52, 0x60, 0x20, 0x60, 0x00, 0xf3}

func putIndexHash(t *testing.T, height int64, h []byte) {
	t.Helper()
	key := append(common.BlockByHeightDBPrefix[:], common.GetByteInt64(height)...)
	old, _, _ := database.MainDB.GetOptional(key)
	if err := database.MainDB.Put(key, h); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if old != nil {
			database.MainDB.Put(key, old)
		} else {
			database.MainDB.Delete(key)
		}
	})
}

func TestBlockhashUnreadableIsALocalFault(t *testing.T) {
	sender := evmTestSender(t)
	addr := evm05Deploy(t, sender, blockhashOf9, 1)
	want := bytes.Repeat([]byte{0x5a}, common.HashLength)
	putIndexHash(t, 9, want)
	at := func(h int64) Block { return Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: h}}} }

	view := func(h int64) (ret []byte, err error) {
		if fault := GuardLocalFault(func() { ret, _, err = implicitView(addr, nil, at(h)) }); fault != nil {
			return nil, fault
		}
		return ret, err
	}
	call := func(h int64) (ret []byte, err error) {
		tx := evmDeployTx(sender, []byte{0}, 200000, 3)
		tx.TxData.Recipient = addr
		if fault := GuardLocalFault(func() { _, ret, _, _, err = EvaluateSC(tx, at(h)) }); fault != nil {
			return nil, fault
		}
		return ret, err
	}
	for name, run := range map[string]func(int64) ([]byte, error){"implicit view": view, "transaction": call} {
		if ret, err := run(10); err != nil || !bytes.Equal(ret, want) {
			t.Fatalf("%s: BLOCKHASH(9) at height 10 = %x, %v", name, ret, err)
		}
		restore := database.FailReadsForTest(common.BlockByHeightDBPrefix)
		ret, err := run(10)
		// Out of range the instruction answers zero and reads nothing.
		far, farErr := run(400)
		restore()
		if !errors.Is(err, ErrLocalStorage) {
			t.Fatalf("%s: an unreadable block hash gave %x, %v; want a local storage fault", name, ret, err)
		}
		if isEVMExecutionError(err) {
			t.Fatalf("%s: the fault reads as a failed execution (fee paid, state moved): %v", name, err)
		}
		if farErr != nil || !bytes.Equal(far, make([]byte, common.HashLength)) {
			t.Fatalf("%s: BLOCKHASH(9) at height 400 = %x, %v; want zero", name, far, farErr)
		}
		// The fault gone, the same run gives the hash again.
		if ret, err := run(10); err != nil || !bytes.Equal(ret, want) {
			t.Fatalf("%s: after the fault cleared: %x, %v", name, ret, err)
		}
	}
}

// A height inside the range with no block indexed is a damaged block index
// (every block below the one being applied is stored), not a zero.
func TestBlockhashOfAMissingIndexEntryIsALocalFault(t *testing.T) {
	key := append(common.BlockByHeightDBPrefix[:], common.GetByteInt64(123456)...)
	if _, found, _ := database.MainDB.GetOptional(key); found {
		t.Skip("height 123456 is stored in this test database")
	}
	err := GuardLocalFault(func() { evmBlockHash(123456) })
	if !errors.Is(err, ErrLocalStorage) {
		t.Fatalf("a missing index entry gave %v, want a local storage fault", err)
	}
}
