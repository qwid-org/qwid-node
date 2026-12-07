package serverrpc

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/wallet"
)

// AUD5-3A-3 (design section 1c): a key registry the node cannot read is an
// error reply to PUBA, never "no keys" - a wallet that read "no keys" would
// offer to open an opened account - and refuses a request about an account
// rather than authenticating it with a local wallet's key.
func TestPUBAFaultIsAnError(t *testing.T) {
	owner := m1RPCNewKey(t)
	m1RPCState(t, owner)
	var reply []byte
	handlePUBA(wallet.PUBAPayload(owner.addr, owner.addr), &reply)
	keys, err := wallet.ParsePUBA(reply)
	if err != nil || !keys.HasPrimary {
		t.Fatalf("setup: PUBA without a fault %s (%v)", reply, err)
	}

	for _, p := range [][2]byte{common.PubKeyRegistrationHeightDBPrefix, common.PubKeyBytesMerkleTrieDBPrefix} {
		pubkeys.InvalidatePubKeyCache(owner.addr.GetBytes())
		restore := database.FailReadsForTest(p)
		reply = nil
		handlePUBA(wallet.PUBAPayload(owner.addr, owner.addr), &reply)
		refused := candidateVerificationKeys("ACCT", owner.addr.GetBytes(), true)
		restore()
		if !strings.Contains(string(reply), `"error"`) || strings.Contains(string(reply), `"hasPrimary":false`) {
			t.Errorf("fault on %s: PUBA answered %s, want an error reply", p, reply)
		}
		if len(refused) != 0 {
			t.Errorf("fault on %s: a request about the account is authenticated by %d local key(s)", p, len(refused))
		}
	}
}
