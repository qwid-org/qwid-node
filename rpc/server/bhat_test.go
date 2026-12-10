package serverrpc

import (
	"bytes"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

// TestBHAT (gap G2): a read-only, unsigned RPC answering the stored block
// hash at a height - 32 bytes - or a text that is never 32 bytes long.
func TestBHAT(t *testing.T) {
	viewTestTip(t, 5)
	want, err := blocks.LoadHashOfBlock(5)
	if err != nil {
		t.Fatal(err)
	}
	bhat := func(payload []byte) []byte {
		t.Helper()
		var reply []byte
		// Unsigned, from a remote address: a no-wallet operation.
		l := &Listener{remoteIP: "192.0.2.7"}
		if err := l.Send(common.BytesToLenAndBytes(append([]byte("BHAT"), payload...)), &reply); err != nil {
			t.Fatal(err)
		}
		return reply
	}
	if got := bhat(common.GetByteInt64(5)); !bytes.Equal(got, want) || len(got) != 32 {
		t.Fatalf("BHAT 5 = %q, want %x", got, want)
	}
	for name, c := range map[string]struct {
		payload []byte
		text    string
	}{
		"not stored": {common.GetByteInt64(6), "no block is stored at height 6"},
		"short":      {make([]byte, 7), "8-byte"},
		"long":       {make([]byte, 9), "8-byte"},
	} {
		got := bhat(c.payload)
		if len(got) == 32 || !strings.Contains(string(got), c.text) {
			t.Fatalf("%s: %q", name, got)
		}
	}
	stop := database.FailReadsForTest(common.BlockByHeightDBPrefix)
	got := bhat(common.GetByteInt64(5))
	stop()
	if len(got) == 32 || !strings.Contains(string(got), "cannot read") {
		t.Fatalf("read fault: %q", got)
	}
}
