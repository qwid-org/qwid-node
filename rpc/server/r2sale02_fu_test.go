package serverrpc

// Adopted from the review of the R2-SALE-02 follow-up (fc320da5): the first
// pins what a node without VOID answers (the runbook quotes it, N5); the
// second keeps F5(b)'s read fault, which the bot meets with its VOID gate
// and DETS with its retryable "try again" text.

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

// What a node without VOID answers the bot's unsigned VOID request:
// "Invalid signature with length 0" from loopback, "Private operations only
// allowed from localhost" from elsewhere - never "Invalid operation".
func TestRevSale02FUOldNodeVOIDReply(t *testing.T) {
	saved := common.ConnectionsWithoutVerification
	var old [][]byte
	for _, op := range saved {
		if string(op) != "VOID" {
			old = append(old, op)
		}
	}
	common.ConnectionsWithoutVerification = old
	defer func() { common.ConnectionsWithoutVerification = saved }()
	for ip, want := range map[string]string{
		"127.0.0.1": "Invalid signature with length 0",
		"192.0.2.7": "Private operations only allowed from localhost",
	} {
		var reply []byte
		l := &Listener{remoteIP: ip}
		if err := l.Send(common.BytesToLenAndBytes(append([]byte("VOID"), make([]byte, common.HashLength)...)), &reply); err != nil {
			t.Fatal(err)
		}
		if string(reply) != want {
			t.Errorf("older node, request from %s: %q, want %q", ip, reply, want)
		}
	}
}

// F5(b): under a read fault of the void record VOID answers a fault text,
// never "CX": the bot moves nothing to settled and confirms nothing without
// VOID's clean "CX" (R2-SALE-02 follow-up N1). DETS answers its retryable
// "try again" text, never a location: a transfer the chain voided must not
// read as confirmed_db, nor as an unknown "TX" (R2-SALE-01).
func TestRevSale02FUVoidReadFaultIsNoAnswer(t *testing.T) {
	viewTestTip(t, 5)
	h := bytes.Repeat([]byte{0xd1}, common.HashLength)
	// On our chain (IX) and voided (CX): a cancelled escrow transfer.
	if err := database.MainDB.Put(append(common.IncludedTxDBPrefix[:], h...), common.GetByteInt64(4)); err != nil {
		t.Fatal(err)
	}
	if err := database.MainDB.Put(append(common.VoidedTxDBPrefix[:], h...), common.VoidedRecord(4, common.VoidedCancelled)); err != nil {
		t.Fatal(err)
	}
	if loc, reply := detsLocation(h); loc != "cancelled" {
		t.Fatalf("setup: DETS %s", short(reply))
	}
	stop := database.FailReadsForTest(common.VoidedTxDBPrefix)
	_, dets := detsLocation(h)
	void := rpcUnsigned(t, "VOID", h)
	stop()
	if bytes.HasPrefix(void, []byte("CX")) || !bytes.HasPrefix(void, []byte("VOID:")) {
		t.Fatalf("VOID under a read fault: %q", void)
	}
	if string(dets) != "the node could not read its transaction index - try again" {
		t.Fatalf("DETS under a read fault of the void record: %s, want the retryable text", short(dets))
	}
}
