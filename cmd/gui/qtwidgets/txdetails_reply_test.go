package qtwidgets

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// detailsTx is a transaction that decodes, and its DETS bytes.
func detailsTx(t *testing.T) (transactionsDefinition.Transaction, []byte) {
	t.Helper()
	tx := transactionsDefinition.Transaction{Height: 3}
	tx.TxData.Amount = 5
	tx.Hash = common.Hash{7, 7, 7}
	if err := tx.Signature.Init([]byte{0, 1, 2, 3}, common.Address{}); err != nil {
		t.Fatal(err)
	}
	b := tx.GetBytes()
	if _, _, err := (&transactionsDefinition.Transaction{}).GetFromBytes(b); err != nil {
		t.Fatalf("test transaction does not decode: %v", err)
	}
	return tx, b
}

func detsTxReply(loc string, txBytes []byte) []byte {
	return append(append([]byte{'T', 'X', byte(len(loc))}, loc...), txBytes...)
}

// The node answers DETS for a hash with "TX" + 1 byte length + location +
// the transaction (rpc/server handleDETS): the view shows the transaction
// and where it is, for every location the node reports.
func TestDetailsShowFoundTransactionAtEveryLocation(t *testing.T) {
	tx, b := detailsTx(t)
	for _, loc := range []string{"confirmed_db", "confirmed_db+escrow", "confirmed_db+multisig", "memory_main",
		"pool_db", "memory_escrow", "memory_multisign", "cancelled", "expired"} {
		got := detailsText(detsTxReply(loc, b))
		if !strings.Contains(got, "Location: "+loc+"\n") || !strings.Contains(got, "Hash: "+tx.Hash.GetHex()) {
			t.Errorf("location %s: the view shows %q", loc, got)
		}
	}
}

// A truncated reply is an error text, never a panic or an empty view; a bare
// "TX" is a transaction the node does not have; any other text (the node's
// "try again") is shown as it is.
func TestDetailsOfTruncatedMissingAndUnreadableReplies(t *testing.T) {
	_, b := detailsTx(t)
	for name, reply := range map[string][]byte{
		"length past the end":       []byte("TX\x20memory"),
		"zero length":               append([]byte("TX\x00"), b...),
		"transaction cut short":     detsTxReply("memory_main", b[:len(b)-5]),
		"no transaction after it":   detsTxReply("memory_main", nil),
		"bytes after a transaction": detsTxReply("memory_main", append(append([]byte{}, b...), 1)),
	} {
		if got := detailsText(reply); !strings.HasPrefix(got, "Cannot read the node's reply: ") {
			t.Errorf("%s: the view shows %q", name, got)
		}
	}
	if got := detailsText([]byte("TX")); got != "Transaction not found" {
		t.Errorf("bare TX: the view shows %q", got)
	}
	const tryAgain = "the node could not read its transaction index - try again"
	if got := detailsText([]byte(tryAgain)); got != tryAgain {
		t.Errorf("try-again reply: the view shows %q", got)
	}
}
