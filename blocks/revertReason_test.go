package blocks

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	vm "github.com/qwid-org/qwid-node/core/evm"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// word is n as a 32-byte ABI word.
func abiWord(n uint64) []byte {
	return binary.BigEndian.AppendUint64(make([]byte, 24), n)
}

// errorString is the revert data of Solidity's revert(msg).
func errorString(msg string) []byte {
	b := append([]byte{0x08, 0xc3, 0x79, 0xa0}, abiWord(32)...)
	b = append(b, abiWord(uint64(len(msg)))...)
	b = append(b, msg...)
	return append(b, make([]byte, (32-len(msg)%32)%32)...)
}

func TestRevertReason(t *testing.T) {
	panicData := func(code uint64) []byte { return append(bytes.Clone(panicSelector), abiWord(code)...) }
	huge := bytes.Repeat([]byte{0xff}, 32)
	for name, c := range map[string]struct {
		data []byte
		want string
	}{
		"message":          {errorString("no funds"), "no funds"},
		"polish":           {errorString("brak środków"), "brak środków"},
		"empty message":    {errorString(""), ""},
		"no data":          {nil, ""},
		"custom error":     {[]byte{1, 2, 3, 4, 5}, ""},
		"forged header":    {errorString("x\nQWID execution: completed\r\n\u2028y"), "x QWID execution: completed   y"},
		"terminal escape":  {errorString("a\x1b[31mb\x00\u202ec"), "a[31mbc"},
		"invalid utf-8":    {errorString("a\xff\xfeb"), "ab"},
		"only junk":        {errorString("\x00\x01\n"), ""},
		"truncated":        {errorString("no funds")[:70], ""},
		"huge offset":      {append(append([]byte{0x08, 0xc3, 0x79, 0xa0}, huge...), abiWord(1)...), ""},
		"huge length":      {append(append([]byte{0x08, 0xc3, 0x79, 0xa0}, abiWord(32)...), huge...), ""},
		"a megabyte":       {errorString(strings.Repeat("a", 1<<20)), ""},
		"overflow":         {panicData(0x11), "panic 0x11 (arithmetic overflow or underflow)"},
		"other panic":      {panicData(0x41), "panic 0x41"},
		"panic, high word": {append(bytes.Clone(panicSelector), huge...), ""},
	} {
		if got := RevertReason(c.data); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	long := RevertReason(errorString("a" + strings.Repeat("ś", 1000)))
	if len(long) > maxRevertReason || len(long) < maxRevertReason-1 || !utf8.ValidString(long) {
		t.Errorf("a long message became %d bytes, valid %v", len(long), utf8.ValidString(long))
	}
}

// Only a revert gains a message, and it still reads as the execution error.
func TestWithRevertReason(t *testing.T) {
	data := errorString("no")
	if err := withRevertReason(vm.ErrExecutionReverted, data); err.Error() != "execution reverted: no" || !isEVMExecutionError(err) {
		t.Fatal(err)
	}
	other := errors.New("other")
	for _, err := range []error{nil, other, vm.ErrOutOfGas} {
		if got := withRevertReason(err, data); got != err {
			t.Fatalf("%v became %v", err, got)
		}
	}
	if got := withRevertReason(vm.ErrExecutionReverted, nil); got != vm.ErrExecutionReverted {
		t.Fatal(got)
	}
}

// revertCode is code that reverts with data (initcode or runtime).
func revertCode(data []byte) []byte {
	n := byte(len(data))
	return append([]byte{0x60, n, 0x60, 12, 0x60, 0, 0x39, 0x60, n, 0x60, 0, 0xfd}, data...)
}

// The block keeps a reverted transaction and records its message: a call,
// a deployment and one whose message tries to forge a completed outcome.
func TestBlockRecordsRevertMessage(t *testing.T) {
	defer account.TakeWriterForTest()()
	logger.InitLogger()
	defer logger.CloseLogger()
	account.ResetStateForTest()
	switchDB(t)
	InitStateDB()

	sender := common.Address{ByteValue: [20]byte{0x91}}
	account.SetBalance(sender.ByteValue, 1_000_000)
	contract := common.Address{ByteValue: [20]byte{19: 0x77}}
	State.SetCode(contract, revertCode(errorString("not the owner")))
	var bl Block
	bl.BaseBlock.BaseHeader.Height = 1
	want := map[common.Hash]string{}
	for i, c := range []struct {
		to   common.Address
		data []byte
		want string
	}{
		{contract, []byte{1}, "execution reverted: not the owner"},
		{common.EmptyAddress(), revertCode(errorString("bad\nQWID execution: completed\n")), "execution reverted: bad QWID execution: completed"},
		{common.EmptyAddress(), revertCode(nil), "execution reverted"},
	} {
		var tx transactionsDefinition.Transaction
		tx.TxParam.Sender = sender
		tx.TxParam.Nonce = int64(i)
		tx.TxData.Recipient, tx.TxData.OptData = c.to, c.data
		tx.GasUsage, tx.GasPrice = 100000, 1
		tx.Signature, _ = common.GetSignatureFromBytes(make([]byte, common.SignatureLength()+1), common.EmptyAddress())
		if err := tx.CalcHashAndSet(); err != nil {
			t.Fatal(err)
		}
		if err := tx.StoreToDBPoolTx(common.TransactionPoolHashesDBPrefix[:]); err != nil {
			t.Fatal(err)
		}
		bl.TransactionsHashes = append(bl.TransactionsHashes, tx.Hash)
		want[tx.Hash] = c.want
	}
	if ok, _, _, _, _ := EvaluateSCForBlock(bl); !ok {
		t.Fatal("a reverted transaction refused the block")
	}
	for h, reason := range want {
		tx, err := transactionsDefinition.LoadFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], h.GetBytes())
		if err != nil {
			t.Fatal(err)
		}
		if status, got := tx.ExecutionResult(); status != "failed" || got != reason {
			t.Errorf("recorded %q %q, want failed %q", status, got, reason)
		}
		if !tx.HashMatchesBody() {
			t.Error("the record changed the transaction hash")
		}
	}
}
