package serverrpc

// Adopted from the review of the R2-SALE-02 follow-up (fc320da5): the first
// pins what a node without VOID answers (the runbook quotes it, N5); the
// second keeps F5(b)'s read fault, which the bot meets with its VOID gate
// (the server's DETS is unchanged by decision).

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

// F5(b): under a read fault of the void record DETS still reads "no void"
// (it may answer confirmed_db), but VOID answers a fault text, never "CX":
// the bot moves nothing to settled and confirms nothing without VOID's clean
// "CX" (R2-SALE-02 follow-up N1).
func TestRevSale02FUVoidReadFaultIsNoAnswer(t *testing.T) {
	viewTestTip(t, 5)
	h := bytes.Repeat([]byte{0xd1}, common.HashLength)
	if err := database.MainDB.Put(append(common.VoidedTxDBPrefix[:], h...), common.VoidedRecord(4, common.VoidedCancelled)); err != nil {
		t.Fatal(err)
	}
	if got := voidedState(h); got != "cancelled" {
		t.Fatalf("setup: %q", got)
	}
	stop := database.FailReadsForTest(common.VoidedTxDBPrefix)
	state := voidedState(h)
	void := rpcUnsigned(t, "VOID", h)
	stop()
	t.Logf("under the fault DETS answers %q, VOID %q", txLocation(true, false, false, false, false, state), void)
	if bytes.HasPrefix(void, []byte("CX")) || !bytes.HasPrefix(void, []byte("VOID:")) {
		t.Fatalf("VOID under a read fault: %q", void)
	}
}
