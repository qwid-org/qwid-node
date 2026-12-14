package tcpip

import (
	"crypto/ecdh"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/logger"
)

// KEM suites of the P2P handshake.
//
// The session keys of a peer link come from an ephemeral key exchange. Until
// this file the exchange was one algorithm, ML-KEM-768, fixed by the build.
// A suite is one or more components joined by "+": every component runs its
// own exchange with its own ephemeral key, and the session secret is all the
// component secrets together (the handshake feeds them to HKDF with a salt
// that binds the suite name and every public key and ciphertext). A link
// stays confidential while ONE component stands.
//
// The catalogue is compiled; a node ACCEPTS the catalogue suites its liboqs
// can run, in catalogue order or in the order of the setting P2P_KEMS, and
// OFFERS the first. Peers whose lists differ agree on the initiator's first
// suite the responder accepts (the responder answers an unaccepted suite with
// its list, once, and the initiator sends a new hello on the same
// connection); the responder's signed reply names its list, so a forged
// answer cannot talk the initiator down. The KEM gives confidentiality only:
// who a peer is rests on the signatures over the transcript.
//
// Components: X25519 (classical, Go's standard library), ML-KEM-768 (module
// lattices, FIPS 203), BIKE-L3 (codes; ephemeral keys only, as here),
// sntrup761 (NTRU lattices; where liboqs builds no BIKE: 32-bit ARM,
// Windows). HQC is not used: liboqs 0.13.0 disables it for a security flaw.
var kemSuiteCatalogue = []string{
	"X25519+ML-KEM-768+BIKE-L3",
	"X25519+ML-KEM-768+sntrup761",
	"X25519+ML-KEM-768",
	"ML-KEM-768",
}

const (
	kemX25519 = "X25519"
	// kemListMaxBytes bounds a list of suite names on the wire.
	kemListMaxBytes = 512
)

// kemPart is one component of a suite.
type kemPart struct {
	name          string
	pubLen, ctLen int
}

// kemSuite is a named list of components with the lengths of their joined
// public keys and ciphertexts.
type kemSuite struct {
	name          string
	parts         []kemPart
	pubLen, ctLen int
}

// newKEMSuite builds the catalogue suite name; an error when the name is not
// in the catalogue or this liboqs build lacks a component.
func newKEMSuite(name string) (*kemSuite, error) {
	known := false
	for _, n := range kemSuiteCatalogue {
		known = known || n == name
	}
	if !known {
		return nil, fmt.Errorf("%q is no KEM suite of this build", name)
	}
	s := &kemSuite{name: name}
	for _, part := range strings.Split(name, "+") {
		p := kemPart{name: part, pubLen: 32, ctLen: 32}
		if part != kemX25519 {
			var k oqs.KeyEncapsulation
			if err := k.Init(part, nil); err != nil {
				return nil, fmt.Errorf("KEM %s: %w", part, err)
			}
			d := k.Details()
			p.pubLen, p.ctLen = d.LengthPublicKey, d.LengthCiphertext
			k.Clean()
		}
		s.parts = append(s.parts, p)
		s.pubLen += p.pubLen
		s.ctLen += p.ctLen
	}
	return s, nil
}

// kemKeys is the initiator's ephemeral key of every component.
type kemKeys struct {
	suite *kemSuite
	oqs   []*oqs.KeyEncapsulation // nil at an X25519 component
	x     []*ecdh.PrivateKey      // nil at a liboqs component
	pub   []byte                  // the components' public keys, joined
}

// generate makes a fresh key of every component.
func (s *kemSuite) generate() (*kemKeys, error) {
	k := &kemKeys{suite: s, oqs: make([]*oqs.KeyEncapsulation, len(s.parts)), x: make([]*ecdh.PrivateKey, len(s.parts))}
	for i, p := range s.parts {
		if p.name == kemX25519 {
			priv, err := ecdh.X25519().GenerateKey(rand.Reader)
			if err != nil {
				k.clean()
				return nil, err
			}
			k.x[i] = priv
			k.pub = append(k.pub, priv.PublicKey().Bytes()...)
			continue
		}
		kem := &oqs.KeyEncapsulation{}
		if err := kem.Init(p.name, nil); err != nil {
			k.clean()
			return nil, err
		}
		k.oqs[i] = kem
		pub, err := kem.GenerateKeyPair()
		if err != nil {
			k.clean()
			return nil, err
		}
		k.pub = append(k.pub, pub...)
	}
	return k, nil
}

// decap opens the responder's joined ciphertexts: the components' secrets,
// joined in the suite's order.
func (k *kemKeys) decap(ct []byte) ([]byte, error) {
	if len(ct) != k.suite.ctLen {
		return nil, fmt.Errorf("KEM ciphertext of %d bytes, %s has %d", len(ct), k.suite.name, k.suite.ctLen)
	}
	var ss []byte
	for i, p := range k.suite.parts {
		part := ct[:p.ctLen]
		ct = ct[p.ctLen:]
		if k.x[i] != nil {
			peer, err := ecdh.X25519().NewPublicKey(part)
			if err != nil {
				return nil, err
			}
			s, err := k.x[i].ECDH(peer)
			if err != nil {
				return nil, err
			}
			ss = append(ss, s...)
			continue
		}
		s, err := k.oqs[i].DecapSecret(part)
		if err != nil {
			return nil, err
		}
		ss = append(ss, s...)
	}
	return ss, nil
}

// clean frees the liboqs keys.
func (k *kemKeys) clean() {
	for _, kem := range k.oqs {
		if kem != nil {
			kem.Clean()
		}
	}
}

// encap is the responder's half: to the initiator's joined public keys it
// returns the joined ciphertexts and the joined secrets.
func (s *kemSuite) encap(pub []byte) (ct, ss []byte, err error) {
	if len(pub) != s.pubLen {
		return nil, nil, fmt.Errorf("KEM key of %d bytes, %s has %d", len(pub), s.name, s.pubLen)
	}
	for _, p := range s.parts {
		part := pub[:p.pubLen]
		pub = pub[p.pubLen:]
		if p.name == kemX25519 {
			peer, err := ecdh.X25519().NewPublicKey(part)
			if err != nil {
				return nil, nil, err
			}
			priv, err := ecdh.X25519().GenerateKey(rand.Reader)
			if err != nil {
				return nil, nil, err
			}
			sec, err := priv.ECDH(peer)
			if err != nil {
				return nil, nil, err
			}
			ct = append(ct, priv.PublicKey().Bytes()...)
			ss = append(ss, sec...)
			continue
		}
		var kem oqs.KeyEncapsulation
		if err := kem.Init(p.name, nil); err != nil {
			return nil, nil, err
		}
		c, sec, err := kem.EncapSecret(part)
		kem.Clean()
		if err != nil {
			return nil, nil, err
		}
		ct = append(ct, c...)
		ss = append(ss, sec...)
	}
	return ct, ss, nil
}

// configureKEMSuites is the accepted list for the setting P2P_KEMS (comma
// separated suite names, in the order of preference). Empty: every catalogue
// suite this build can run, in catalogue order. A name that is no catalogue
// suite, or that this liboqs cannot run, is left out with a WARNING; a
// setting that leaves nothing leaves no suite - the handshake then fails
// closed, never on a suite the operator did not list.
func configureKEMSuites(setting string) []*kemSuite {
	names := kemSuiteCatalogue
	listed := strings.TrimSpace(setting) != ""
	if listed {
		names = nil
		for _, n := range strings.Split(setting, ",") {
			if n = strings.TrimSpace(n); n != "" {
				names = append(names, n)
			}
		}
	}
	var out []*kemSuite
	seen := map[string]bool{}
	for _, n := range names {
		if seen[n] {
			continue
		}
		seen[n] = true
		s, err := newKEMSuite(n)
		if err != nil {
			if listed {
				logger.GetLogger().Printf("WARNING: P2P_KEMS: %v - left out", err)
			}
			continue
		}
		out = append(out, s)
	}
	if len(out) == 0 {
		logger.GetLogger().Println("WARNING: no P2P KEM suite available (P2P_KEMS, liboqs build): peer links cannot be made")
	}
	return out
}

var (
	kemSuitesMu sync.RWMutex
	kemSuites   = configureKEMSuites(os.Getenv("P2P_KEMS"))
)

// acceptedKEMSuites is this node's list, the offered suite first.
func acceptedKEMSuites() []*kemSuite {
	kemSuitesMu.RLock()
	defer kemSuitesMu.RUnlock()
	return kemSuites
}

// kemListOf is the wire form of a list: the names joined by commas.
func kemListOf(suites []*kemSuite) string {
	names := make([]string, len(suites))
	for i, s := range suites {
		names[i] = s.name
	}
	return strings.Join(names, ",")
}

// suiteNamed is the suite of that name in suites, or nil.
func suiteNamed(suites []*kemSuite, name string) *kemSuite {
	for _, s := range suites {
		if s.name == name {
			return s
		}
	}
	return nil
}

// firstCommonSuite is the first of ours that the peer's list names, or nil.
func firstCommonSuite(ours []*kemSuite, peerList string) *kemSuite {
	theirs := map[string]bool{}
	for _, n := range strings.Split(peerList, ",") {
		theirs[n] = true
	}
	for _, s := range ours {
		if theirs[s.name] {
			return s
		}
	}
	return nil
}

// kemHintMagic starts the responder's answer to a hello whose suite it does
// not accept: magic ‖ LB(its list). msg2 starts with a length of at most 32
// (a scheme name), so the two cannot be confused. The hint is not signed:
// the initiator only uses it to choose its next hello, and the signed msg2
// decides whether that choice was honest.
var kemHintMagic = []byte("QWKR")

func encodeKEMHint(list string) []byte {
	return append(append([]byte{}, kemHintMagic...), common.BytesToLenAndBytes([]byte(list))...)
}

// parseKEMHint: the list of a hint frame; ok false when frame is no hint.
func parseKEMHint(frame []byte) (list string, ok bool, err error) {
	if len(frame) < len(kemHintMagic) || string(frame[:len(kemHintMagic)]) != string(kemHintMagic) {
		return "", false, nil
	}
	b, rest, lerr := common.BytesWithLenToBytes(frame[len(kemHintMagic):])
	if lerr != nil || len(rest) != 0 || len(b) > kemListMaxBytes {
		return "", true, errors.New("malformed KEM suite list")
	}
	return string(b), true, nil
}

// Frame room. A handshake frame leaves the node's key and signature the room
// a 16,384-byte frame (maxHandshakeFrame) leaves beside plain ML-KEM-768 -
// the consensus bounds of a primary scheme are computed for that - whatever
// the suite's KEM part weighs: the KEM part is not counted against it.
const (
	kemBaselineName = len("ML-KEM-768")
	kemBaselinePub  = 1184
	kemBaselineCt   = 1088
	// maxHandshakeWire is what a handshake frame may declare when the
	// reader does not know the suite's lengths (tests, relays).
	maxHandshakeWire = 64 * 1024
)

// helloWithinFrame: msg1 of total bytes under a suite whose name and KEM key
// have these lengths (the SUITE's, never lengths the frame declares).
func helloWithinFrame(total, kemName, kemPub int) bool {
	return total-kemName-kemPub <= maxHandshakeFrame-kemBaselineName-kemBaselinePub
}

// responseWithinFrame: msg2 of total bytes under a suite whose ciphertext
// has kemCt bytes, carrying a suite list of kemList bytes.
func responseWithinFrame(total, kemCt, kemList int) bool {
	return total-kemCt-(4+kemList) <= maxHandshakeFrame-kemBaselineCt
}

// helloFrameCap is the largest msg1 any of suites can need: the room of the
// node's key beside the heaviest suite's name and key. A longer frame is
// refused as oversized before it is parsed (the charged refusal, as a frame
// over 16,384 bytes was before suites).
func helloFrameCap(suites []*kemSuite) int {
	most := kemBaselineName + kemBaselinePub
	for _, s := range suites {
		if n := len(s.name) + s.pubLen; n > most {
			most = n
		}
	}
	return maxHandshakeFrame - kemBaselineName - kemBaselinePub + most
}

// responseFrameCap is the largest msg2 a responder can send under suite.
func responseFrameCap(suite *kemSuite) int {
	return maxHandshakeFrame - kemBaselineCt + suite.ctLen + 4 + kemListMaxBytes
}

// kemSuitesRefusal is non-nil when the node has no KEM suite: every peer
// link, the node's own self-nonce link included, would fail.
func kemSuitesRefusal(suites []*kemSuite, setting string) error {
	if len(suites) > 0 {
		return nil
	}
	if strings.TrimSpace(setting) != "" {
		return fmt.Errorf("P2P_KEMS=%q names no key-exchange suite this node can run (the suites: %s) - correct or remove the setting", setting, strings.Join(kemSuiteCatalogue, ", "))
	}
	return errors.New("this liboqs build has none of the key-exchange algorithms of the P2P handshake (ML-KEM-768) - install liboqs 0.13.0")
}

// RequireKEMSuites is the node's start-up check: an error when no peer link
// could be made for want of a key-exchange suite.
func RequireKEMSuites() error {
	return kemSuitesRefusal(acceptedKEMSuites(), os.Getenv("P2P_KEMS"))
}

// shortName cuts a peer-supplied name for an error or a log line.
func shortName(s string) string {
	if len(s) > 64 {
		return s[:64] + "..."
	}
	return s
}
