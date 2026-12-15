package tcpip

import (
	"bytes"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
)

// Protocol 3G-1: the hello and the response name the presented key's
// signature scheme, the node id is common.KeyID(name, key), and a signature
// is judged under that name alone.

const sphincsA, sphincsB = "SPHINCS+-SHA2-128s-simple", "SPHINCS+-SHAKE-128s-simple"

// Two nodes whose primary is a hash-based scheme complete the handshake.
func TestHandshakeV3WithASphincsPrimary(t *testing.T) {
	a, b := newTestIdentityWith(t, sphincsA), newTestIdentityWith(t, sphincsA)
	if a.Scheme != sphincsA {
		t.Fatalf("the identity names scheme %q", a.Scheme)
	}
	want, err := common.KeyID(sphincsA, b.PubKey)
	if err != nil || b.Address.ByteValue != want.ByteValue {
		t.Fatalf("the node id is not KeyID(scheme, key): %v", err)
	}
	// 128s signs in seconds: give the exchange room.
	setHandshakeTimeoutsForTest(t, 60*time.Second, 60*time.Second, 120*time.Second)
	ca, cb := net.Pipe()
	defer ca.Close()
	defer cb.Close()
	var rAddr common.Address
	var rErr error
	done := make(chan struct{})
	go func() { rAddr, _, rErr = HandshakeResponder(cb, b, NonceTopic); close(done) }()
	iAddr, _, iErr := HandshakeInitiator(ca, a, NonceTopic)
	<-done
	if iErr != nil || rErr != nil {
		t.Fatalf("handshake: initiator %v, responder %v", iErr, rErr)
	}
	if iAddr != b.Address || rAddr != a.Address {
		t.Fatal("wrong peer ids learned")
	}
}

// A hello of the handshake before 3G-1 (version 2) is another version: no
// work, no charge.
func TestHelloOfVersion2IsAnotherVersion(t *testing.T) {
	self, peer := newTestIdentity(t), newTestIdentity(t)
	hello := encodeHello(NonceTopic, ourNetTag(t), kemAlg, peer.Scheme, peer.PubKey, bytes.Repeat([]byte{4}, 32), kemPubForTest(t))
	if hello[4] != handshakeVersion {
		t.Fatalf("this build's hello has version %d, want %d", hello[4], handshakeVersion)
	}
	hello[4] = 2
	before := kemEncapsulations.Load()
	err := respondTo(t, self, NonceTopic, hello)
	if !errors.Is(err, ErrHandshakeVersion) || handshakePenalised(err) {
		t.Fatalf("a version 2 hello: %v", err)
	}
	if kemEncapsulations.Load() != before {
		t.Fatal("a refused hello cost a KEM encapsulation")
	}
}

// A key presented under a name it is no key of - another length, a scheme
// outside the roster, no name - is malformed: refused before any KEM work
// and not charged.
func TestHelloWithAWrongSchemeNameIsMalformed(t *testing.T) {
	self, peer := newTestIdentity(t), newTestIdentity(t)
	for name, scheme := range map[string]string{
		"a scheme of another key length": common.SigName2(),
		"a scheme outside the roster":    "OV-Ip-pkc",
		"an unknown scheme":              "NO-SUCH-SCHEME",
		"no name":                        "",
	} {
		t.Run(name, func(t *testing.T) {
			before := kemEncapsulations.Load()
			err := respondTo(t, self, NonceTopic, encodeHello(NonceTopic, ourNetTag(t), kemAlg, scheme, peer.PubKey, bytes.Repeat([]byte{5}, 32), kemPubForTest(t)))
			if !errors.Is(err, ErrHandshakeMalformed) || handshakePenalised(err) {
				t.Fatalf("got %v, want an uncharged malformed hello", err)
			}
			if kemEncapsulations.Load() != before {
				t.Fatal("a refused hello cost a KEM encapsulation")
			}
		})
	}
}

// Two schemes of one key length: a key and its signature are of the scheme
// they name. Under the twin's name the id is another and the signature does
// not verify.
func TestSignatureUnderATwinSchemeDoesNotVerify(t *testing.T) {
	id := newTestIdentityWith(t, sphincsA)
	twin, err := peerIDOf(sphincsB, id.PubKey)
	if err != nil {
		t.Skipf("%s: %v", sphincsB, err)
	}
	if twin.ByteValue == id.Address.ByteValue {
		t.Fatal("one node id for one key under two schemes")
	}
	tr := handshakeTranscript(roleInitiator, NonceTopic, kemAlg, make([]byte, 32), make([]byte, 32), []byte{1}, []byte{2}, id.Address, id.Address)
	sig, err := signTranscript(id, tr)
	if err != nil {
		t.Fatal(err)
	}
	if !verifyPeer(tr, sig, sphincsA, id.PubKey) {
		t.Fatal("the signature does not verify under its own scheme")
	}
	if verifyPeer(tr, sig, sphincsB, id.PubKey) {
		t.Fatal("the signature verifies under the twin scheme's name")
	}
}
