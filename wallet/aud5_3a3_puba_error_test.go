package wallet

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// AUD5-3A-3 fix round 1: the node's answer to PUBA on a key registry it
// cannot read is an error, never "no keys" - read as no keys, a wallet
// would plan an opening for an opened account.
const pubaFaultReply = `{"error":"the node could not read its key registry - try again"}`

func TestParsePUBARefusesTheNodesErrorReply(t *testing.T) {
	keys, err := ParsePUBA([]byte(pubaFaultReply))
	if err == nil {
		t.Fatalf("the fault reply parsed as an answer: %+v", keys)
	}
	if !strings.Contains(err.Error(), "the node could not read its key registry") {
		t.Fatalf("the error does not carry the node's message: %v", err)
	}
	keys, err = ParsePUBA([]byte(`{"hasPrimary":true,"addresses":[{"address":"` + strings.Repeat("05", common.AddressLength) + `","primary":true}]}`))
	if err != nil || !keys.HasPrimary || len(keys.Keys) != 1 {
		t.Fatalf("a normal reply: %+v %v", keys, err)
	}
	if _, err := ParsePUBA([]byte(`{"error":""}`)); err != nil {
		t.Fatalf("an empty error field is no error: %v", err)
	}

	common.SetChainTagForTest(t, deriveTagA)
	w := identityTestWallet(t, 227)
	if spare, rec, ok, err := OpeningFromPUBA(w, []byte(pubaFaultReply), true, false, true); err == nil || ok || rec != nil ||
		spare != (common.Address{}) {
		t.Fatalf("the fault reply built an opening (ok %v rec %x err %v)", ok, rec, err)
	}
}
