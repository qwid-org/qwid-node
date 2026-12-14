package tcpip

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/wallet"
	"golang.org/x/crypto/hkdf"
)

// Handshake v2 (stage 3B, design section 1; KEYS-05, GENESIS-05). A 3B node
// speaks only this version (flag day): a v1 hello begins with the uint32
// length of a public key, never with handshakeMagic, and is refused before
// any work and without a charge.
//
// msg1 (initiator -> responder), handshake v2:
//
//	"QWP2" ‖ version(1) ‖ topic(2) ‖ net(8) ‖ LB(kem) ‖ LB(schemeI) ‖ LB(pubI) ‖ nonceI(32) ‖ LB(kemPubI)
//
// msg2 (responder -> initiator): LB(schemeR) ‖ LB(pubR) ‖ nonceR(32) ‖ LB(kemCt) ‖ LB(kemList) ‖ LB(sigR)
// (or, once, "QWKR" ‖ LB(kemList) to a hello whose suite it does not accept; kemsuite.go)
//
// Version 3 (protocol 3G-1): each presented key travels with its signature
// scheme's name. The node id is common.KeyID(name, key) and a signature is
// judged under that name alone - a key names its scheme everywhere, so the
// handshake has no second derivation by key length. A version 2 hello is
// another version (flag day, as 3B was).
// msg3 (initiator -> responder): LB(sigI)
//
// net is the first 8 bytes of the ChainTag. Each signature signs
// common.SigningMessage(KindP2P, H(T)) of the transcript T with the signer's
// role (handshakeTranscript), so it binds the ChainTag, the role, the topic,
// the KEM name and material, and both node ids.
var handshakeMagic = [4]byte{'Q', 'W', 'P', '2'}

const (
	handshakeVersion       byte = 4
	handshakeTranscriptTag      = "QWID-P2P-HS-v4"
	roleInitiator          byte = 'I'
	roleResponder          byte = 'R'

	handshakeNonceLen = 32
	maxHandshakeFrame = 16 * 1024 // msg1 with a MAYO-5 key is ~6.8 KB; 16 KB is generous

	// helloPreludeLen is magic, version, topic and net.
	helloPreludeLen = 4 + 1 + 2 + 8
)

// Handshake deadlines (KEYS-07, design section 1 "Deadlines"). The
// responder waits at most handshakeHelloTimeout for msg1 and at most
// handshakeFinishTimeout for msg3 after it wrote msg2, and the whole
// exchange lasts at most handshakeTimeout; the initiator keeps
// handshakeTimeout only. 5 s, not less: two lost segments on a mobile link
// already take 3 s. They sit on the raw connection, before the encrypted
// wrap, and are cleared on every exit. A deadline that expires is an
// ordinary transport error: it charges nobody. Tests shorten them
// (setHandshakeTimeoutsForTest); handshakeTimeoutsMu guards them because
// listeners outlive a test.
var (
	handshakeTimeoutsMu    sync.RWMutex
	handshakeHelloTimeout  = 5 * time.Second
	handshakeFinishTimeout = 5 * time.Second
	handshakeTimeout       = 10 * time.Second
)

// currentHandshakeTimeouts returns hello, finish and total.
func currentHandshakeTimeouts() (hello, finish, total time.Duration) {
	handshakeTimeoutsMu.RLock()
	defer handshakeTimeoutsMu.RUnlock()
	return handshakeHelloTimeout, handshakeFinishTimeout, handshakeTimeout
}

// earlier returns the earlier of two times.
func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// kemAlg is the name of the KEM suite this node offers first (kemsuite.go);
// empty when no suite is available. The suite's name travels in the hello
// and in the transcript.
var kemAlg = func() string {
	if s := acceptedKEMSuites(); len(s) > 0 {
		return s[0].name
	}
	return ""
}()

var handshakeEncInfo = []byte("QWID-P2P-ENC-v4")

// kemEncapsulations counts the responder's KEM encapsulations (tests show
// that a refused hello cost none).
var kemEncapsulations atomic.Int64

// localHandshakeIdentity is this node's identity for a handshake; tests
// replace it.
var localHandshakeIdentity = activeWalletIdentity

// networkTag is the network field of the hello: the first 8 bytes of the
// ChainTag. ErrHandshakeNoChainTag while the tag is unset.
func networkTag() ([8]byte, error) {
	var n [8]byte
	tag, err := common.ChainTag()
	if err != nil {
		return n, fmt.Errorf("handshake: %w: %v", ErrHandshakeNoChainTag, err)
	}
	copy(n[:], tag[:8])
	return n, nil
}

// deriveSessionKeys turns the KEM shared secret into two directional AEAD
// keys. salt is H(transcript with role 0): the keys depend on everything
// both parties agreed on.
func deriveSessionKeys(ss, salt []byte, initiator bool) (*SessionKeys, error) {
	r := hkdf.New(sha256.New, ss, salt, handshakeEncInfo)
	okm := make([]byte, 64)
	if _, err := io.ReadFull(r, okm); err != nil {
		return nil, err
	}
	keyI2R, keyR2I := okm[:32], okm[32:]
	if initiator {
		return &SessionKeys{WriteKey: keyI2R, ReadKey: keyR2I}, nil
	}
	return &SessionKeys{WriteKey: keyR2I, ReadKey: keyI2R}, nil
}

// HandshakeIdentity is this node's signing identity for the handshake.
type HandshakeIdentity struct {
	Scheme  string                            // the signature scheme PubKey is of (the node's primary)
	PubKey  []byte                            // primary public key bytes
	Address common.Address                    // nodeID = common.KeyID(Scheme, PubKey)
	Sign    func(data []byte) ([]byte, error) // returns scheme-flagged sig bytes wallet.Verify accepts
}

// encodeHello builds msg1.
func encodeHello(topic [2]byte, netTag [8]byte, kem, scheme string, pub, nonceI, kemPubI []byte) []byte {
	b := make([]byte, 0, helloPreludeLen+16+len(kem)+len(scheme)+len(pub)+len(nonceI)+len(kemPubI))
	b = append(b, handshakeMagic[:]...)
	b = append(b, handshakeVersion)
	b = append(b, topic[:]...)
	b = append(b, netTag[:]...)
	b = append(b, common.BytesToLenAndBytes([]byte(kem))...)
	b = append(b, common.BytesToLenAndBytes([]byte(scheme))...)
	b = append(b, common.BytesToLenAndBytes(pub)...)
	b = append(b, nonceI...)
	b = append(b, common.BytesToLenAndBytes(kemPubI)...)
	return b
}

// encodeResponse builds msg2: LB(schemeR) || LB(pubR) || nonceR || LB(kemCt)
// || LB(kemList) || LB(sigR). kemList is the responder's accepted suites.
func encodeResponse(scheme string, pub, nonceR, kemCt []byte, kemList string, sig []byte) []byte {
	m2 := append(common.BytesToLenAndBytes([]byte(scheme)), common.BytesToLenAndBytes(pub)...)
	m2 = append(m2, nonceR...)
	m2 = append(m2, common.BytesToLenAndBytes(kemCt)...)
	m2 = append(m2, common.BytesToLenAndBytes([]byte(kemList))...)
	return append(m2, common.BytesToLenAndBytes(sig)...)
}

// hello is a parsed msg1. through says how far parsing got, so the
// responder can judge the prelude and the KEM name even of a hello whose
// later fields are malformed (the checks run in the design's order).
type hello struct {
	topic   [2]byte
	netTag  [8]byte
	kem     string
	scheme  string
	pub     []byte
	nonce   []byte
	kemPub  []byte
	through int
}

const (
	helloParsedPrelude = 1
	helloParsedKEM     = 2
	helloParsedAll     = 3
)

// parseHello parses msg1: fewer than 5 bytes, another magic or another
// version is ErrHandshakeVersion; a short or bad field after it
// ErrHandshakeMalformed. Trailing bytes are ignored, as in every handshake
// message.
func parseHello(b []byte) (hello, error) {
	var h hello
	if len(b) < 5 || !bytes.Equal(b[:4], handshakeMagic[:]) || b[4] != handshakeVersion {
		return h, fmt.Errorf("handshake: %w", ErrHandshakeVersion)
	}
	if len(b) < helloPreludeLen {
		return h, fmt.Errorf("handshake: %w: hello prelude of %d bytes", ErrHandshakeMalformed, len(b))
	}
	copy(h.topic[:], b[5:7])
	copy(h.netTag[:], b[7:15])
	h.through = helloParsedPrelude
	kem, rest, err := common.BytesWithLenToBytes(b[helloPreludeLen:])
	if err != nil {
		return h, fmt.Errorf("handshake: %w: hello kem name", ErrHandshakeMalformed)
	}
	h.kem = string(kem)
	h.through = helloParsedKEM
	scheme, rest, err := common.BytesWithLenToBytes(rest)
	if err != nil {
		return h, fmt.Errorf("handshake: %w: hello scheme name", ErrHandshakeMalformed)
	}
	h.scheme = string(scheme)
	pub, rest, err := common.BytesWithLenToBytes(rest)
	if err != nil || len(rest) < handshakeNonceLen {
		return h, fmt.Errorf("handshake: %w: hello key or nonce", ErrHandshakeMalformed)
	}
	kemPub, _, err := common.BytesWithLenToBytes(rest[handshakeNonceLen:])
	if err != nil {
		return h, fmt.Errorf("handshake: %w: hello kem key", ErrHandshakeMalformed)
	}
	h.pub, h.nonce, h.kemPub = pub, rest[:handshakeNonceLen], kemPub
	h.through = helloParsedAll
	return h, nil
}

// handshakeTranscript is what a signature covers, through H(T) and
// common.SigningMessage(KindP2P, ·):
//
//	LB("QWID-P2P-HS-v4") ‖ role ‖ topic ‖ LB(kem) ‖ LB(kemList) ‖ nonceI ‖ nonceR ‖ LB(kemPubI) ‖ LB(kemCt) ‖ idI(20) ‖ idR(20)
//
// role is the SIGNER's ('I' or 'R'; 0 for the key-derivation salt). With
// both ids in both signatures and the role byte, a responder's signature
// sent back to it as an initiator's (reflection, GENESIS-05) verifies
// nowhere, and a relay cannot present another identity to one side
// (KEYS-05 misbinding). Binding the KEM public key and ciphertext makes the
// KEM material authenticated.
//
// What it does NOT give is peer pinning (S1-10): the dialer accepts any
// validly signed identity at an address, so an active attacker on the path
// can terminate both legs with its own key and relay. Integrity of what
// matters - transactions, blocks, nonces - rests on their own signatures,
// verified against the on-chain key registry whichever peer relayed them.
// kemList is the responder's accepted suites as msg2 carries them: both
// signatures cover it, so the initiator can tell a suite it was talked down
// to from one the responder really required.
func transcriptWithList(role byte, topic [2]byte, kem, kemList string, nonceI, nonceR, kemPubI, kemCt []byte, idI, idR common.Address) []byte {
	b := make([]byte, 0, 4+len(handshakeTranscriptTag)+3+8+len(kem)+len(kemList)+len(nonceI)+len(nonceR)+8+len(kemPubI)+len(kemCt)+2*common.AddressLength)
	b = append(b, common.BytesToLenAndBytes([]byte(handshakeTranscriptTag))...)
	b = append(b, role)
	b = append(b, topic[:]...)
	b = append(b, common.BytesToLenAndBytes([]byte(kem))...)
	b = append(b, common.BytesToLenAndBytes([]byte(kemList))...)
	b = append(b, nonceI...)
	b = append(b, nonceR...)
	b = append(b, common.BytesToLenAndBytes(kemPubI)...)
	b = append(b, common.BytesToLenAndBytes(kemCt)...)
	b = append(b, idI.GetBytes()...)
	b = append(b, idR.GetBytes()...)
	return b
}

// sessionSalt is the HKDF salt: H(transcript with role 0).
func sessionSalt(topic [2]byte, kem, kemList string, nonceI, nonceR, kemPubI, kemCt []byte, idI, idR common.Address) ([]byte, error) {
	return common.CalcHashToByte(transcriptWithList(0, topic, kem, kemList, nonceI, nonceR, kemPubI, kemCt, idI, idR))
}

// signTranscript signs common.SigningMessage(KindP2P, H(t)) - never the
// bare transcript, which carries no ChainTag.
func signTranscript(self HandshakeIdentity, t []byte) ([]byte, error) {
	h, err := common.CalcHashToByte(t)
	if err != nil {
		return nil, err
	}
	msg, err := common.SigningMessage(common.KindP2P, h)
	if err != nil {
		return nil, fmt.Errorf("handshake: %w: %v", ErrHandshakeNoChainTag, err)
	}
	return self.Sign(msg)
}

func writeFrame(c net.Conn, payload []byte) error {
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(payload)))
	if _, err := c.Write(hdr[:]); err != nil {
		return err
	}
	_, err := c.Write(payload)
	return err
}

func readFrame(c net.Conn, maxLen int) ([]byte, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(c, hdr[:]); err != nil {
		return nil, err
	}
	n := int(binary.BigEndian.Uint32(hdr[:]))
	if n < 0 || n > maxLen {
		return nil, fmt.Errorf("handshake: %w: length %d, max %d", ErrHandshakeFrameTooLarge, n, maxLen)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(c, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

func randNonce() ([]byte, error) {
	n := make([]byte, handshakeNonceLen)
	_, err := rand.Read(n)
	return n, err
}

// verifyPeer authenticates the peer's signature over the transcript t
// (common.SigningMessage(KindP2P, H(t))) against the pubkey it presented.
// The key is self-certifying here (open peering: the nodeID is derived from
// the key, not looked up in a registry), so the signature is judged under
// the scheme(s) matching the PRESENTED key rather than this node's current
// chain configuration — two nodes on opposite sides of a voted scheme change
// must still be able to connect, or the lagging node could never sync the
// very blocks that would teach it the new scheme. Pause flags are a
// consensus policy and are deliberately not applied to transport
// authentication.
func verifyPeer(t, sig []byte, scheme string, peerPubKey []byte) bool {
	if len(sig) < 1 {
		return false
	}
	h, err := common.CalcHashToByte(t)
	if err != nil {
		return false
	}
	msg, err := common.SigningMessage(common.KindP2P, h)
	if err != nil {
		return false
	}
	// Under the scheme the peer named, whichever slot byte its signature
	// carries: the peer may be on the other side of a scheme change, and the
	// name it presents says what its key is (peerIDOf judged name and key).
	return wallet.Verify(msg, sig, peerPubKey, scheme, scheme, false, false)
}

// peerIDOf is the node id of a presented key: common.KeyID of the scheme it
// names. Refused (no charge) when the name is no scheme of the protocol
// roster or the key is not of that scheme's length.
func peerIDOf(scheme string, pub []byte) (common.Address, error) {
	if !oqs.IsFixedLengthSignatureScheme(scheme) || !oqs.ProtocolSchemeAllowed(scheme) {
		return common.Address{}, fmt.Errorf("handshake: %w: %q is no signature scheme of the protocol roster", ErrHandshakeMalformed, scheme)
	}
	if n, err := oqs.PubKeyLength(scheme); err != nil || n != len(pub) {
		return common.Address{}, fmt.Errorf("handshake: %w: a key of %d bytes is no %s key", ErrHandshakeMalformed, len(pub), scheme)
	}
	id, err := common.KeyID(scheme, pub)
	if err != nil {
		return common.Address{}, fmt.Errorf("handshake: %w: %v", ErrHandshakeMalformed, err)
	}
	id.Primary = true
	return id, nil
}

// checkSelfRule: on the self-nonce topic the peer must be this node
// (NETWORK-04), on every other topic it must not be.
func checkSelfRule(topic [2]byte, peer, self common.Address) error {
	isSelf := bytes.Equal(peer.GetBytes(), self.GetBytes())
	if topic == SelfNonceTopic && !isSelf {
		return fmt.Errorf("handshake: %w: peer %x", ErrHandshakeNotSelf, peer.GetBytes())
	}
	if topic != SelfNonceTopic && isSelf {
		return fmt.Errorf("handshake: %w (topic %s)", ErrHandshakeSelf, string(topic[:]))
	}
	return nil
}

// HandshakeInitiator runs the dialing side on topic, returns the peer's
// VERIFIED nodeID, and derives the directional AEAD session keys from an
// ephemeral KEM exchange bound into the signed transcript.
func HandshakeInitiator(c net.Conn, self HandshakeIdentity, topic [2]byte) (common.Address, *SessionKeys, error) {
	return handshakeInitiatorWith(c, self, topic, acceptedKEMSuites())
}

// handshakeInitiatorWith is HandshakeInitiator with the node's accepted KEM
// suites given (the first is offered).
func handshakeInitiatorWith(c net.Conn, self HandshakeIdentity, topic [2]byte, suites []*kemSuite) (common.Address, *SessionKeys, error) {
	netTag, err := networkTag()
	if err != nil {
		return common.Address{}, nil, err
	}
	if len(suites) == 0 {
		return common.Address{}, nil, fmt.Errorf("handshake: %w: none available in this build", ErrHandshakeKEM)
	}
	_, _, total := currentHandshakeTimeouts()
	_ = c.SetDeadline(time.Now().Add(total))
	defer c.SetDeadline(time.Time{}) // clear for the normal receive loop

	suite := suites[0]
	var (
		nonceI, m2 []byte
		keys       *kemKeys
	)
	// At most two hellos: the offered suite, and - when the responder answers
	// with the list it accepts instead - our first suite of that list.
	for attempt := 0; ; attempt++ {
		if nonceI, err = randNonce(); err != nil {
			return common.Address{}, nil, err
		}
		if keys, err = suite.generate(); err != nil {
			return common.Address{}, nil, err
		}
		defer keys.clean()
		if err := writeFrame(c, encodeHello(topic, netTag, suite.name, self.Scheme, self.PubKey, nonceI, keys.pub)); err != nil {
			return common.Address{}, nil, err
		}
		if m2, err = readFrame(c, responseFrameCap(suite)); err != nil {
			return common.Address{}, nil, err
		}
		list, isHint, herr := parseKEMHint(m2)
		if !isHint {
			break
		}
		if herr != nil {
			return common.Address{}, nil, fmt.Errorf("handshake: %w: %v", ErrHandshakeMalformed, herr)
		}
		next := firstCommonSuite(suites, list)
		if attempt > 0 || next == nil || next == suite {
			return common.Address{}, nil, fmt.Errorf("handshake: %w: the peer accepts %q, we accept %q", ErrHandshakeKEM, shortName(list), kemListOf(suites))
		}
		suite = next
	}
	kemPubI := keys.pub

	// msg2: LB(schemeR) || LB(pubR) || nonceR || LB(kemCt) || LB(kemList) || LB(sigR)
	peerSchemeBytes, m2rest, err := common.BytesWithLenToBytes(m2)
	if err != nil {
		return common.Address{}, nil, fmt.Errorf("handshake: %w: responder scheme name", ErrHandshakeMalformed)
	}
	peerScheme := string(peerSchemeBytes)
	peerPub, rest, err := common.BytesWithLenToBytes(m2rest)
	if err != nil || len(rest) < handshakeNonceLen {
		return common.Address{}, nil, fmt.Errorf("handshake: %w: responder hello", ErrHandshakeMalformed)
	}
	nonceR := rest[:handshakeNonceLen]
	kemCt, rest2, err := common.BytesWithLenToBytes(rest[handshakeNonceLen:])
	if err != nil {
		return common.Address{}, nil, fmt.Errorf("handshake: %w: responder kem", ErrHandshakeMalformed)
	}
	listBytes, rest3, err := common.BytesWithLenToBytes(rest2)
	if err != nil || len(listBytes) > kemListMaxBytes {
		return common.Address{}, nil, fmt.Errorf("handshake: %w: responder kem suites", ErrHandshakeMalformed)
	}
	kemList := string(listBytes)
	sigR, _, err := common.BytesWithLenToBytes(rest3)
	if err != nil {
		return common.Address{}, nil, fmt.Errorf("handshake: %w: responder sig", ErrHandshakeMalformed)
	}
	if len(kemCt) != suite.ctLen {
		return common.Address{}, nil, fmt.Errorf("handshake: %w: kem ciphertext of %d bytes", ErrHandshakeMalformed, len(kemCt))
	}
	if !responseWithinFrame(len(m2), suite.ctLen, len(kemList)) {
		return common.Address{}, nil, fmt.Errorf("handshake: %w: responder key and signature", ErrHandshakeFrameTooLarge)
	}
	idR, err := peerIDOf(peerScheme, peerPub)
	if err != nil {
		return common.Address{}, nil, err
	}
	if err := checkSelfRule(topic, idR, self.Address); err != nil {
		return common.Address{}, nil, err
	}
	if !verifyPeer(transcriptWithList(roleResponder, topic, suite.name, kemList, nonceI, nonceR, kemPubI, kemCt, self.Address, idR), sigR, peerScheme, peerPub) {
		return common.Address{}, nil, fmt.Errorf("handshake: responder: %w", ErrHandshakeSignature)
	}
	// The responder signed the suites it accepts: the suite in use must be
	// our first of them. Otherwise something on the path answered our first
	// hello in its place to talk us down - refused, nobody charged.
	if want := firstCommonSuite(suites, kemList); want != suite {
		return common.Address{}, nil, fmt.Errorf("handshake: %w: suite %q in use although the peer accepts %q (a forged suite answer on the path)", ErrHandshakeKEM, suite.name, shortName(kemList))
	}
	// decapsulate -> shared secret; derive keys
	ss, err := keys.decap(kemCt)
	if err != nil {
		return common.Address{}, nil, err
	}
	salt, err := sessionSalt(topic, suite.name, kemList, nonceI, nonceR, kemPubI, kemCt, self.Address, idR)
	if err != nil {
		return common.Address{}, nil, err
	}
	sKeys, err := deriveSessionKeys(ss, salt, true)
	if err != nil {
		return common.Address{}, nil, err
	}

	// msg3: sigI
	sigI, err := signTranscript(self, transcriptWithList(roleInitiator, topic, suite.name, kemList, nonceI, nonceR, kemPubI, kemCt, self.Address, idR))
	if err != nil {
		return common.Address{}, nil, err
	}
	if err := writeFrame(c, common.BytesToLenAndBytes(sigI)); err != nil {
		return common.Address{}, nil, err
	}
	return idR, sKeys, nil
}

// HandshakeResponder runs the accepting side of topic's listener, returns
// the peer's VERIFIED nodeID, and derives the directional AEAD session keys
// by encapsulating to the initiator's ephemeral KEM public key. Every check
// of the hello - version, topic, network, KEM, key length, the self rule -
// runs before the encapsulation and the signature, and none of them charges
// the peer.
func HandshakeResponder(c net.Conn, self HandshakeIdentity, topic [2]byte) (common.Address, *SessionKeys, error) {
	return handshakeResponderWith(c, self, topic, acceptedKEMSuites())
}

// handshakeResponderWith is HandshakeResponder with the node's accepted KEM
// suites given.
func handshakeResponderWith(c net.Conn, self HandshakeIdentity, topic [2]byte, suites []*kemSuite) (common.Address, *SessionKeys, error) {
	netTag, err := networkTag()
	if err != nil {
		return common.Address{}, nil, err // nothing read, nothing signed
	}
	if len(suites) == 0 {
		return common.Address{}, nil, fmt.Errorf("handshake: %w: none available in this build", ErrHandshakeKEM)
	}
	kemList := kemListOf(suites)
	// Deadlines on the raw connection: msg1 within the hello timeout, the
	// work and msg2 within the total, msg3 within the finish timeout after
	// msg2 was written - never past the total.
	helloWait, finishWait, totalWait := currentHandshakeTimeouts()
	start := time.Now()
	end := start.Add(totalWait)
	defer c.SetDeadline(time.Time{})

	var (
		h     hello
		m1    []byte
		suite *kemSuite
	)
	// At most two hellos: one naming a suite we do not accept is answered
	// with our list, once, and the initiator may send another.
	for attempt := 0; ; attempt++ {
		_ = c.SetDeadline(earlier(time.Now().Add(helloWait), end))
		if m1, err = readFrame(c, helloFrameCap(suites)); err != nil {
			if attempt > 0 && !errors.Is(err, ErrHandshakeFrameTooLarge) {
				// We answered its suite with our list and no second
				// hello came: it accepts none of ours.
				return common.Address{}, nil, fmt.Errorf("handshake: %w: the peer offered a suite outside %q and sent no other (%v)", ErrHandshakeKEM, kemList, err)
			}
			return common.Address{}, nil, err
		}
		_ = c.SetDeadline(end)
		var perr error
		h, perr = parseHello(m1)
		if errors.Is(perr, ErrHandshakeVersion) {
			return common.Address{}, nil, perr
		}
		if h.through >= helloParsedPrelude {
			if h.topic != topic {
				return common.Address{}, nil, fmt.Errorf("handshake: %w: %q on the %q listener", ErrHandshakeTopic, h.topic[:], topic[:])
			}
			if h.netTag != netTag {
				return common.Address{}, nil, fmt.Errorf("handshake: %w: network %x, ours %x", ErrHandshakeNetwork, h.netTag[:], netTag[:])
			}
		}
		if h.through >= helloParsedKEM {
			if suite = suiteNamed(suites, h.kem); suite == nil {
				if attempt > 0 {
					return common.Address{}, nil, fmt.Errorf("handshake: %w: %q, we accept %q", ErrHandshakeKEM, shortName(h.kem), kemList)
				}
				if err := writeFrame(c, encodeKEMHint(kemList)); err != nil {
					return common.Address{}, nil, err
				}
				continue
			}
		}
		if perr != nil {
			return common.Address{}, nil, perr
		}
		break
	}
	// The KEM key has exactly its suite's length; then the node's key must
	// fit the room every suite leaves it.
	if len(h.kemPub) != suite.pubLen {
		return common.Address{}, nil, fmt.Errorf("handshake: %w: kem key of %d bytes", ErrHandshakeMalformed, len(h.kemPub))
	}
	if !helloWithinFrame(len(m1), len(suite.name), suite.pubLen) {
		return common.Address{}, nil, fmt.Errorf("handshake: %w: initiator key", ErrHandshakeFrameTooLarge)
	}
	idI, err := peerIDOf(h.scheme, h.pub)
	if err != nil {
		return common.Address{}, nil, err
	}
	if err := checkSelfRule(topic, idI, self.Address); err != nil {
		return common.Address{}, nil, err
	}

	nonceR, err := randNonce()
	if err != nil {
		return common.Address{}, nil, err
	}
	// encapsulate to the initiator's ephemeral KEM keys
	kemEncapsulations.Add(1)
	kemCt, ss, err := suite.encap(h.kemPub)
	if err != nil {
		return common.Address{}, nil, fmt.Errorf("handshake: %w: %v", ErrHandshakeMalformed, err)
	}
	salt, err := sessionSalt(topic, suite.name, kemList, h.nonce, nonceR, h.kemPub, kemCt, idI, self.Address)
	if err != nil {
		return common.Address{}, nil, err
	}
	keys, err := deriveSessionKeys(ss, salt, false)
	if err != nil {
		return common.Address{}, nil, err
	}

	sigR, err := signTranscript(self, transcriptWithList(roleResponder, topic, suite.name, kemList, h.nonce, nonceR, h.kemPub, kemCt, idI, self.Address))
	if err != nil {
		return common.Address{}, nil, err
	}
	if err := writeFrame(c, encodeResponse(self.Scheme, self.PubKey, nonceR, kemCt, kemList, sigR)); err != nil {
		return common.Address{}, nil, err
	}
	_ = c.SetDeadline(earlier(time.Now().Add(finishWait), end))

	// msg3: sigI
	m3, err := readFrame(c, maxHandshakeFrame)
	if err != nil {
		return common.Address{}, nil, err
	}
	sigI, _, err := common.BytesWithLenToBytes(m3)
	if err != nil {
		return common.Address{}, nil, fmt.Errorf("handshake: %w: initiator confirm", ErrHandshakeMalformed)
	}
	if !verifyPeer(transcriptWithList(roleInitiator, topic, suite.name, kemList, h.nonce, nonceR, h.kemPub, kemCt, idI, self.Address), sigI, h.scheme, h.pub) {
		return common.Address{}, nil, fmt.Errorf("handshake: initiator: %w", ErrHandshakeSignature)
	}
	return idI, keys, nil
}

// activeWalletIdentity builds this node's HandshakeIdentity from the active wallet.
//
// Sign byte-extraction: wallet.Wallet.Sign(data, primary) (wallet/wallet.go)
// prepends a scheme byte (0=primary/Falcon-512, 1=secondary/MAYO-5) to the raw
// signature and stores that combined slice in common.Signature.ByteValue via
// Init(). Signature.GetBytes() (common/types.go) returns ByteValue verbatim —
// i.e. exactly the scheme-flagged bytes wallet.Verify expects at sig[0]. This
// matches how the RPC client signs requests (cmd/sendingTransaction/main.go
// SignMessage: `line = append(line, sign.GetBytes()...)`) and how
// rpc/server/server.go's Listener.Send receives/verifies them
// (`signatureBytes = left; ...; wallet.Verify(..., signatureBytes, ...)`).
// common.Signature has NO GetSignature() method — GetBytes() is the only and
// correct accessor. Confirmed via a throwaway round-trip test (wallet.Sign ->
// GetBytes -> wallet.Verify) during implementation; see hs-task-2-report.md.
func activeWalletIdentity() (HandshakeIdentity, error) {
	w := wallet.GetActiveWallet()
	if w == nil {
		return HandshakeIdentity{}, fmt.Errorf("handshake: no active wallet")
	}
	pub := w.Account1.PublicKey.GetBytes()
	addr, err := common.KeyID(w.SigName, pub)
	if err != nil {
		return HandshakeIdentity{}, err
	}
	addr.Primary = true
	return HandshakeIdentity{
		Scheme:  w.SigName,
		PubKey:  pub,
		Address: addr,
		Sign: func(d []byte) ([]byte, error) {
			sig, err := w.Sign(d, true)
			if err != nil {
				return nil, err
			}
			return sig.GetBytes(), nil // scheme-flagged bytes wallet.Verify accepts
		},
	}, nil
}

// logPeerAuthenticated logs the node id a handshake verified on topic from
// ip. Nothing gates on it: peering stays open (any peer completing the
// handshake with a valid signature is accepted); the per-(topic, ip) table of
// verified ids it used to fill was never read and grew without bound
// (AUD5-3B-10).
func logPeerAuthenticated(topic [2]byte, ip [4]byte, id common.Address) {
	logger.GetLogger().Printf("peer authenticated: topic=%s ip=%v nodeID=%x", string(topic[:]), ip, id.ByteValue)
}
