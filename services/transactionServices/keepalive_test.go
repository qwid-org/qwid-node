package transactionServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/message"
	"github.com/qwid-org/qwid-node/tcpip"
)

// The transaction-topic keepalive is an EMPTY "tx" message. It must round-trip
// the wire encoding, pass CheckValidMessage on the receiver (an invalid message
// triggers a ban), and carry zero transactions so the handler treats it as a
// no-op.
func TestKeepaliveMessageIsValidAndEmpty(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()

	ka, err := GenerateTransactionMsg(nil, []byte("tx"), tcpip.TransactionTopic)
	if err != nil {
		t.Fatalf("GenerateTransactionMsg: %v", err)
	}
	isValid, amsg := message.CheckValidMessage(ka.GetBytes())
	if !isValid {
		t.Fatal("keepalive message failed CheckValidMessage - receivers would ban the sender")
	}
	d := amsg.(message.TransactionsMessage).DecodeTransactionTopic()
	// A keepalive under any other topic would get its sender penalised (M1).
	if d.ForeignFields != 0 || d.Undecodable != 0 {
		t.Fatalf("keepalive decodes with %d foreign field(s) and %d undecodable item(s)", d.ForeignFields, d.Undecodable)
	}
	if total := len(d.Transactions); total != 0 {
		t.Fatalf("keepalive must carry zero transactions, got %d", total)
	}
}
