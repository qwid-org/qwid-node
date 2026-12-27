package qtwidgets

import (
	"bytes"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/keyactions"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/wallet"
)

func TestCancelTransaction(t *testing.T) {
	w := &wallet.Wallet{MainAddress: common.Address{ByteValue: [20]byte{7}}}
	target := bytes.Repeat([]byte{0xab}, common.HashLength)
	stats, err := common.Marshal(statistics.Stats{Height: 77}, common.StatDBPrefix)
	if err != nil {
		t.Fatal(err)
	}
	asked := []string{}
	node := func(reply string) func([]byte) []byte {
		return func(line []byte) []byte {
			asked = append(asked, string(line[:4]))
			if string(line[:4]) == "STAT" {
				return stats
			}
			if want := append(append([]byte("CNCL"), w.MainAddress.GetBytes()...), target...); !bytes.Equal(line, want) {
				t.Fatalf("asked %x, want %x", line, want)
			}
			return []byte(reply)
		}
	}

	// A held escrow transfer: a cancellation transaction naming it.
	tx, text, err := cancelTransaction(w, node("escrow cancellation transaction required"), " "+hex.EncodeToString(target)+"\n")
	if err != nil || text != "" || tx == nil {
		t.Fatalf("%v %q %v", tx, text, err)
	}
	named, ok := tx.CancellationTarget()
	if !ok || !bytes.Equal(named.GetBytes(), target) || tx.Height != 77 || tx.TxData.Amount != 0 ||
		tx.TxData.Recipient != w.MainAddress || tx.TxParam.Sender != w.MainAddress ||
		tx.GasPrice != keyactions.DefaultGasPrice || tx.GasUsage < tx.MinGasUsage() || tx.Hash == (common.Hash{}) {
		t.Fatalf("wrong cancellation: %+v", tx)
	}

	// Anything else is the node's answer, and nothing is built.
	for _, reply := range []string{"transaction cancelled locally", "you are not the owner of transaction", "Timeout"} {
		if tx, text, err := cancelTransaction(w, node(reply), hex.EncodeToString(target)); tx != nil || text != reply || err != nil {
			t.Errorf("%q: %v %q %v", reply, tx, text, err)
		}
	}

	asked = nil
	for _, bad := range []string{"", "xyz", "abcd", strings.Repeat("ab", 33)} {
		if _, _, err := cancelTransaction(w, node(""), bad); err == nil || len(asked) > 0 {
			t.Errorf("hash %q: error %v, node asked %v", bad, err, asked)
		}
	}
}
