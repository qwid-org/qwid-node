package blocks

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

// BLOCKHASH read the block index on every execution of the instruction: a
// full block of it took over six seconds, for about 1.5 QWD of fees. One
// execution now reads a height once, and the next one reads it again.
func TestBlockhashReadsAHeightOncePerExecution(t *testing.T) {
	sender := evmTestSender(t)
	code := append(bytes.Repeat([]byte{0x60, 0x09, 0x40, 0x50}, 60), blockhashOf9...) // 60 x PUSH1 9 BLOCKHASH POP
	addr := evm05Deploy(t, sender, code, 1)
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 10}}}
	tx := evmDeployTx(sender, []byte{0}, 200000, 3)
	tx.TxData.Recipient = addr

	key := append(common.BlockByHeightDBPrefix[:], common.GetByteInt64(9)...)
	for name, run := range map[string]func() ([]byte, error){
		"transaction": func() (ret []byte, err error) { _, ret, _, _, err = EvaluateSC(tx, bl); return },
		"DEX call": func() (ret []byte, err error) {
			_, ret, _, _, err = EvaluateSCDex(addr, sender, []byte{0}, tx, bl)
			return
		},
		"implicit view": func() (ret []byte, err error) { ret, _, err = implicitView(addr, nil, bl); return },
		"RPC view":      func() (ret []byte, err error) { _, _, ret, _, _, err = viewForRPC(addr, []byte{0}, bl); return },
	} {
		// Another block at the height, as after a rewind: the second run must see it.
		for _, b := range []byte{0x5a, 0xa5} {
			want := bytes.Repeat([]byte{b}, common.HashLength)
			putIndexHash(t, 9, want)
			reads := 0
			restore := database.FailReadsWhereForTest(func(k []byte) bool {
				if bytes.Equal(k, key) {
					reads++
				}
				return false
			})
			ret, err := run()
			restore()
			if err != nil || !bytes.Equal(ret, want) {
				t.Fatalf("%s: BLOCKHASH(9) = %x, %v; want %x", name, ret, err, want)
			}
			if reads != 1 {
				t.Errorf("%s: 61 BLOCKHASH of one height read the index %d times, want 1", name, reads)
			}
		}
	}
}
