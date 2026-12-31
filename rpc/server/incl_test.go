package serverrpc

import (
	"bytes"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

// INCL answers the including block's height, not the height a transaction was
// signed for; no answer is never "in no block".
func TestINCL(t *testing.T) {
	genesis, unlisted := genesisDB(t)
	included := bytes.Repeat([]byte{0xa7}, 32)
	key := append(append([]byte{}, common.IncludedTxDBPrefix[:]...), included...)
	if err := database.MainDB.Put(key, common.GetByteInt64(59)); err != nil {
		t.Fatal(err)
	}
	at := func(h int64) string { return "IH" + string(common.GetByteInt64(h)) }
	for name, c := range map[string]struct {
		hash []byte
		want string
	}{"included": {included, at(59)}, "genesis": {genesis, at(0)}, "in no block": {unlisted, "IH"}} {
		if got := rpcUnsigned(t, "INCL", c.hash); string(got) != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	texts := map[string][]byte{"short": rpcUnsigned(t, "INCL", included[:31]), "empty": rpcUnsigned(t, "INCL", nil)}
	restore := database.FailReadsWhereForTest(func(k []byte) bool { return bytes.Equal(k, key) })
	texts["read fault"] = rpcUnsigned(t, "INCL", included)
	restore()
	for name, got := range texts {
		if !strings.HasPrefix(string(got), "INCL: ") || len(got) <= 10 {
			t.Errorf("%s: %q", name, got)
		}
	}
}
