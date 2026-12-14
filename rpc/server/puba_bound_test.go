package serverrpc

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"

	"github.com/qwid-org/qwid-node/wallet"
)

// Stage 2B, KEYS-01: PUBA, asked about an identity and some key ids, names
// those bound to ANOTHER identity, so a wallet refuses to publish a reveal
// consensus would never apply (recoveryplan).
func TestPUBANamesKeysBoundElsewhere(t *testing.T) {
	owner := m1RPCNewKey(t)
	m1RPCState(t, owner)
	other, unknown := rpcAddress(0x77), rpcAddress(0x78)

	ask := func(identity common.Address) wallet.RegisteredKeys {
		t.Helper()
		var reply []byte
		handlePUBA(wallet.PUBAPayload(identity, owner.addr, unknown), &reply)
		keys, err := wallet.ParsePUBA(reply)
		if err != nil {
			t.Fatalf("PUBA reply %s: %v", reply, err)
		}
		return keys
	}
	if keys := ask(other); !keys.KeyBoundElsewhere(owner.addr.ByteValue) || keys.KeyBoundElsewhere(unknown.ByteValue) {
		t.Fatalf("PUBA for another identity: bound elsewhere %x", keys.BoundElsewhere)
	}
	if keys := ask(owner.addr); len(keys.BoundElsewhere) != 0 {
		t.Fatalf("PUBA for the key's own identity names it bound elsewhere: %x", keys.BoundElsewhere)
	}
}

func TestPUBANormalised(t *testing.T) {
	defer account.TakeWriterForTest()()

	owner := m1RPCNewKey(t)
	m1RPCState(t, owner)
	t.Cleanup(account.SnapshotStateForTest())
	h := max(common.GetHeight(), int64(2))
	a := account.GetAccount(owner.addr.ByteValue, h)
	a.RecoveryPendingHeight = h
	a.RecoveryPendingCommit = [common.AddressLength]byte{7}
	a.SparePendingCommit = [common.AddressLength]byte{8}
	account.SetAccountForTest(a)
	query := func() wallet.RegisteredKeys {
		var reply []byte
		handlePUBA(wallet.PUBAPayload(owner.addr, owner.addr), &reply)
		keys, err := wallet.ParsePUBA(reply)
		if err != nil {
			t.Fatal(err)
		}
		return keys
	}
	if query().RecoveryPending.ByteValue != a.RecoveryPendingCommit {
		t.Fatal("pending commitment missing before break")
	}
	account.RecordSchemeBreak(h)
	after := query()
	if after.RecoveryPending.ByteValue != ([common.AddressLength]byte{}) || after.SparePending.ByteValue != ([common.AddressLength]byte{}) {
		t.Fatal("PUBA returned a voided pending commitment")
	}
}
