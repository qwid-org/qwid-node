package nonceServices

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Audit 2026-12-05 NETWORK-02: a received nonce is kept as an oracle proof or
// attestation; its unsigned fields are cleared first, hash unchanged.
func TestReceivedNonceWithoutUnsignedFields(t *testing.T) {
	tx := m10Nonce(0x11)
	tx.TxData.Recipient = common.GetDelegatedAccountAddress(1)
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	h := tx.Hash
	tx.OutputLogs = bytes.Repeat([]byte{'x'}, 1<<20)
	tx.ContractAddress.ByteValue[0] = 0x77
	got := firstNonce(map[[2]byte]transactionsDefinition.Transaction{tcpip.NonceTopic: *tx})
	if len(got.OutputLogs) != 0 || got.ContractAddress.ByteValue != ([common.AddressLength]byte{}) {
		t.Fatal("a received nonce kept its unsigned fields")
	}
	if got.Hash != h || !got.HashMatchesBody() {
		t.Fatal("clearing changed the nonce's hash")
	}
}
