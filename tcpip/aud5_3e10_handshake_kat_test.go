package tcpip

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
)

// Ruling R12 (test b): the handshake's verifyPeer tries every enabled scheme
// of the presented key's length, before any authentication. A scheme whose
// known answer fails on this liboqs must neither stop the node nor make an
// honest signature fail (a failure there is a BanIP): the node checks only
// the schemes it runs or installs, never one a peer names.
func TestHandshakeIgnoresKnownAnswerOfSchemeNotInForce(t *testing.T) {
	const other = "ML-DSA-44" // Dilithium2's key length; not in force here
	if common.SigName() == other || common.SigName2() == other {
		t.Skip("the test network runs " + other)
	}
	var peer common.Address
	peer.ByteValue[0] = 0x43
	tr := handshakeTranscript(roleInitiator, NonceTopic, "ML-KEM-768", bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32),
		bytes.Repeat([]byte{3}, 8), bytes.Repeat([]byte{4}, 8), peer, peer)
	id := newTestIdentityWith(t, other)
	sig, err := signTranscript(id, tr)
	if err != nil {
		t.Fatal(err)
	}
	sig[0] = 1

	t.Cleanup(oqs.FailKnownAnswerForTest(other))
	var stops int
	t.Cleanup(oqs.SetKnownAnswerFailureHookForTest(func(error) { stops++ }))
	if !verifyPeer(tr, sig, id.Scheme, id.PubKey) {
		t.Fatal("an honest signature of a scheme not in force failed (a BanIP) because of its known answer")
	}
	if stops != 0 || oqs.KnownAnswerRefusal() != nil {
		t.Fatalf("a peer-named scheme stopped the node (%d) or set the refusal (%v)", stops, oqs.KnownAnswerRefusal())
	}
}
