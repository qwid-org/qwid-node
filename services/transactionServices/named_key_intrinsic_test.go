package transactionServices

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Protocol 3G-1 (final review I2): an enclosed key that names a scheme no
// chain can run, or whose length is not its named scheme's, is wrong in the
// transaction's own bytes and the compiled roster - whatever this node's
// state - so its relay is charged, on gossip and on a sync body alike, even
// when the sender's signature is good. A roster scheme that is merely not in
// force here is state (a replacement one side has not applied) and is not.
func TestMalformedNamedKeyIsIntrinsic(t *testing.T) {
	settledHeight(t)
	savedSync := common.IsSyncing.Load()
	common.IsSyncing.Store(false)
	t.Cleanup(func() { common.IsSyncing.Store(savedSync) })
	sender := m1NewKey(t)
	m1Fund(t, []common.Address{sender.addr})
	sender.register(t)

	spareLen, err := oqs.PubKeyLength(common.SigName2())
	if err != nil {
		t.Fatal(err)
	}
	key := bytes.Repeat([]byte{7}, spareLen)
	otherRoster := ""
	for _, s := range oqs.ProtocolSchemes() {
		if s != common.SigName() && s != common.SigName2() {
			otherRoster = s
			break
		}
	}
	otherLen, err := oqs.PubKeyLength(otherRoster)
	if err != nil {
		t.Fatal(err)
	}
	with := func(scheme string, k []byte) transactionsDefinition.Transaction {
		tx := m1Transfer(sender.addr, 0, 1)
		tx.TxData.Pubkey = common.PubKey{ByteValue: k, Scheme: scheme}
		if est := tx.GasUsageEstimate(); est > tx.GasUsage {
			tx.GasUsage = est
		}
		return sender.signed(t, tx)
	}
	for _, c := range []struct {
		name   string
		scheme string
		key    []byte
		want   bool
	}{
		{"a scheme outside the roster", "NO-SUCH-SCHEME", key, true},
		{"an OV scheme, never admissible", "OV-Is", key, true},
		{"a roster scheme with a key one byte short", common.SigName2(), key[1:], true},
		{"a roster scheme with a key one byte long", common.SigName2(), append(append([]byte{}, key...), 1), true},
		{"a well-formed key of a roster scheme not in force here", otherRoster, bytes.Repeat([]byte{7}, otherLen), false},
	} {
		tx := with(c.scheme, c.key)
		if got := intrinsicVerifyFailure(tx); got != c.want {
			t.Errorf("gossip: %s: intrinsic %v, want %v", c.name, got, c.want)
		}
		if got := bodyShapeFailure(tx); got != c.want {
			t.Errorf("sync body: %s: shape failure %v, want %v", c.name, got, c.want)
		}
	}
}
