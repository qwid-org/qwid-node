package serverrpc

import (
	"bytes"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

func rpcUnsigned(t *testing.T, op string, payload []byte) []byte {
	t.Helper()
	var reply []byte
	l := &Listener{remoteIP: "192.0.2.7"} // a no-wallet operation, from a remote address
	if err := l.Send(common.BytesToLenAndBytes(append([]byte(op), payload...)), &reply); err != nil {
		t.Fatal(err)
	}
	return reply
}

// TestVOID (R2-SALE-02 review F1): an unsigned RPC answering the block
// height of a transaction's void record - the block the saleBot and the
// runbook count a cancellation's depth from. One test per reply kind: the
// record (fixed 11 bytes), none ("CX"), the usage text and the read-fault
// texts, every text longer than a record reply so it can never parse as one,
// and never "not voided" for a read it could not make.
func TestVOID(t *testing.T) {
	viewTestTip(t, 5)
	voided := bytes.Repeat([]byte{0xc1}, common.HashLength)
	record := common.VoidedRecord(1040, common.VoidedCancelled)
	if err := database.MainDB.Put(append(common.VoidedTxDBPrefix[:], voided...), record); err != nil {
		t.Fatal(err)
	}
	got := rpcUnsigned(t, "VOID", voided)
	if !bytes.Equal(got, append([]byte("CX"), record...)) || len(got) != 11 || common.GetInt64FromByte(got[2:10]) != 1040 {
		t.Fatalf("voided: %q", got)
	}
	if got := rpcUnsigned(t, "VOID", bytes.Repeat([]byte{0xc2}, common.HashLength)); string(got) != "CX" {
		t.Fatalf("not voided: %q", got)
	}
	badLen := bytes.Repeat([]byte{0xc4}, common.HashLength)
	if err := database.MainDB.Put(append(common.VoidedTxDBPrefix[:], badLen...), record[:8]); err != nil {
		t.Fatal(err)
	}
	texts := map[string][]byte{
		"short":         rpcUnsigned(t, "VOID", voided[:31]),
		"long":          rpcUnsigned(t, "VOID", append(append([]byte{}, voided...), 0)),
		"empty":         rpcUnsigned(t, "VOID", nil),
		"record length": rpcUnsigned(t, "VOID", badLen),
	}
	stop := database.FailReadsForTest(common.VoidedTxDBPrefix)
	texts["read fault"] = rpcUnsigned(t, "VOID", voided)
	stop()
	saved := database.MainDB
	database.MainDB = nil
	texts["no database"] = rpcUnsigned(t, "VOID", voided)
	database.MainDB = saved
	want := map[string]string{"short": "VOID: needs", "long": "VOID: needs", "empty": "VOID: needs", "record length": "VOID: the void record has 8 bytes", "read fault": "VOID: cannot read", "no database": "VOID: the node has no block database"}
	for name, got := range texts {
		if !strings.HasPrefix(string(got), want[name]) || len(got) <= 11 {
			t.Errorf("%s: %q", name, got)
		}
	}
}
