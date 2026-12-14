package tcpip

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// Stage 3E section 5 (CRYPTOIMPL-02): the handshake verifies through
// wallet.Verify, so its signatures follow the canonical encoding - flag
// exactly 0 or 1, the body exactly the scheme's length (the table of the
// other verify sites is blocks.TestSignatureFlagMustBeZeroOrOne).
func TestSignatureFlagMustBeZeroOrOne(t *testing.T) {
	var peer common.Address
	peer.ByteValue[0] = 0x42
	tr := handshakeTranscript(roleInitiator, NonceTopic, "ML-KEM-768", bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32),
		bytes.Repeat([]byte{3}, 8), bytes.Repeat([]byte{4}, 8), peer, peer)

	spare := newTestIdentityWith(t, common.SigName2())
	sig, err := signTranscript(spare, tr)
	if err != nil {
		t.Fatal(err)
	}
	sig[0] = 1 // the secondary slot
	if !verifyPeer(tr, sig, spare.Scheme, spare.PubKey) {
		t.Fatal("control: the canonical secondary signature does not verify")
	}
	for f := 2; f <= 255; f++ {
		bad := append([]byte(nil), sig...)
		bad[0] = byte(f)
		if verifyPeer(tr, bad, spare.Scheme, spare.PubKey) {
			t.Fatalf("a secondary signature under flag %d verifies", f)
		}
	}
	if verifyPeer(tr, sig[:len(sig)-1], spare.Scheme, spare.PubKey) {
		t.Fatal("a secondary signature one byte short verifies")
	}

	primary := newTestIdentity(t)
	var psig []byte
	for i := 0; i < 200 && (len(psig) == 0 || psig[len(psig)-1] != 0); i++ {
		if psig, err = signTranscript(primary, tr); err != nil {
			t.Fatal(err)
		}
	}
	if psig[len(psig)-1] != 0 {
		t.Fatal("no primary signature ending in a zero byte in 200 draws")
	}
	if !verifyPeer(tr, psig, primary.Scheme, primary.PubKey) {
		t.Fatal("control: the canonical primary signature does not verify")
	}
	if verifyPeer(tr, append([]byte{0}, bytes.TrimRight(psig[1:], "\x00")...), primary.Scheme, primary.PubKey) {
		t.Fatal("a primary signature with its trailing zeros removed verifies")
	}
}
