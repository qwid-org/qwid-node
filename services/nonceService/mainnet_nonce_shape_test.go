package nonceServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/message"
)

// Review 2026-12-18: a nonce message carrying anything but one nonce under
// NN or SS - here a nonce plus a batch of transactions - is refused and its
// sender charged once; nothing in it is verified.
func TestNonceMessageWithTransactionsChargesItsSender(t *testing.T) {
	_, charges := wiredNode(t)
	tx := make([][]byte, 50)
	for i := range tx {
		tx[i] = []byte{byte(i), 1, 2, 3}
	}
	m := message.TransactionsMessage{
		BaseMessage: message.BaseMessage{Head: []byte("nn"), ChainID: common.GetChainID()},
		TransactionsBytes: map[[2]byte][][]byte{
			{'N', 'N'}: {[]byte{9, 9, 9}},
			{'T', 'T'}: tx,
		},
	}
	OnMessage(faultPeer, m.GetBytes())
	if *charges != 1 {
		t.Fatalf("sender charged %d time(s), want once", *charges)
	}
}
