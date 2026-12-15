package tcpip

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

const (
	hybridSuite = "X25519+ML-KEM-768+BIKE-L3"
	plainSuite  = "ML-KEM-768"
)

// suitesForTest builds the named suites or skips when this liboqs lacks one.
func suitesForTest(t *testing.T, names ...string) []*kemSuite {
	t.Helper()
	var out []*kemSuite
	for _, n := range names {
		s, err := newKEMSuite(n)
		if err != nil {
			t.Skipf("this liboqs build has no %s: %v", n, err)
		}
		out = append(out, s)
	}
	return out
}

// Every suite of the catalogue this build can run: both sides derive one
// secret, of every component's secret together, and a ciphertext changed in
// ANY component's part gives another secret (or an error) - no component is
// decorative.
func TestKEMSuiteRoundTripAndEveryComponentCounts(t *testing.T) {
	ran := 0
	for _, name := range kemSuiteCatalogue {
		s, err := newKEMSuite(name)
		if err != nil {
			t.Logf("%s not available here: %v", name, err)
			continue
		}
		ran++
		keys, err := s.generate()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(keys.pub) != s.pubLen {
			t.Fatalf("%s: public part %d bytes, suite says %d", name, len(keys.pub), s.pubLen)
		}
		ct, ssR, err := s.encap(keys.pub)
		if err != nil || len(ct) != s.ctLen {
			t.Fatalf("%s: encap: %v (%d bytes, suite says %d)", name, err, len(ct), s.ctLen)
		}
		ssI, err := keys.decap(ct)
		if err != nil || !bytes.Equal(ssI, ssR) || len(ssI) < 32*len(s.parts) {
			t.Fatalf("%s: the two sides do not share one secret of all components (%v, %d bytes)", name, err, len(ssI))
		}
		off := 0
		for _, p := range s.parts {
			bad := append([]byte{}, ct...)
			bad[off+p.ctLen/2] ^= 0x40
			if got, err := keys.decap(bad); err == nil && bytes.Equal(got, ssR) {
				t.Errorf("%s: a changed %s ciphertext still gives the same secret", name, p.name)
			}
			off += p.ctLen
		}
		if _, _, err := s.encap(keys.pub[1:]); err == nil {
			t.Errorf("%s: a short public part was accepted", name)
		}
		keys.clean()
	}
	if ran == 0 {
		t.Skip("no catalogue suite available in this liboqs build")
	}
}

// The setting P2P_KEMS: empty means every catalogue suite this build can
// run, in catalogue order (the hybrid first); a list is taken in its own
// order; a name outside the catalogue is dropped, and a setting that leaves
// nothing leaves NO suite - the handshake then fails closed, it never falls
// back to a default the operator removed.
func TestKEMSuitesFromSetting(t *testing.T) {
	suitesForTest(t, hybridSuite, plainSuite)
	names := func(ss []*kemSuite) string {
		var n []string
		for _, s := range ss {
			n = append(n, s.name)
		}
		return strings.Join(n, ",")
	}
	if got := names(configureKEMSuites("")); !strings.HasPrefix(got, hybridSuite+",") || !strings.HasSuffix(got, plainSuite) {
		t.Fatalf("default suites %q: want the hybrid first and plain ML-KEM-768 last", got)
	}
	if got := names(configureKEMSuites(plainSuite + ", " + hybridSuite)); got != plainSuite+","+hybridSuite {
		t.Fatalf("a listed order is not kept: %q", got)
	}
	if got := names(configureKEMSuites("Kyber512,NO-SUCH," + plainSuite)); got != plainSuite {
		t.Fatalf("names outside the catalogue were not dropped: %q", got)
	}
	if got := configureKEMSuites("NO-SUCH"); len(got) != 0 {
		t.Fatalf("a setting naming no known suite fell back to %q", names(got))
	}
}

// shake runs both sides over a pipe, each with its own accepted suites.
func shake(t *testing.T, initiator, responder []*kemSuite) (iKeys, rKeys *SessionKeys, iErr, rErr error) {
	t.Helper()
	a, b := newTestIdentity(t), newTestIdentity(t)
	ca, cb := net.Pipe()
	defer ca.Close()
	defer cb.Close()
	done := make(chan struct{})
	go func() {
		_, rKeys, rErr = handshakeResponderWith(cb, b, NonceTopic, responder)
		if rErr != nil {
			cb.Close()
		}
		close(done)
	}()
	_, iKeys, iErr = handshakeInitiatorWith(ca, a, NonceTopic, initiator)
	if iErr != nil {
		ca.Close()
	}
	<-done
	return
}

func requireSameSession(t *testing.T, what string, i, r *SessionKeys, iErr, rErr error) {
	t.Helper()
	if iErr != nil || rErr != nil {
		t.Fatalf("%s: initiator %v, responder %v", what, iErr, rErr)
	}
	if !bytes.Equal(i.WriteKey, r.ReadKey) || !bytes.Equal(i.ReadKey, r.WriteKey) {
		t.Fatalf("%s: the two sides derived different session keys", what)
	}
}

// Two nodes whose lists differ agree on the initiator's first suite the
// responder accepts - without a new connection - so a build that prefers a
// new suite still connects to one that does not know it.
func TestHandshakeAgreesOnACommonSuite(t *testing.T) {
	all := suitesForTest(t, hybridSuite, plainSuite)
	hybrid, plain := all[:1], all[1:]
	i, r, iErr, rErr := shake(t, all, all)
	requireSameSession(t, "both prefer the hybrid", i, r, iErr, rErr)
	i, r, iErr, rErr = shake(t, all, plain)
	requireSameSession(t, "the responder accepts only the plain suite", i, r, iErr, rErr)
	i, r, iErr, rErr = shake(t, plain, all)
	requireSameSession(t, "the initiator offers only the plain suite", i, r, iErr, rErr)

	_, _, iErr, rErr = shake(t, hybrid, plain)
	for side, err := range map[string]error{"initiator": iErr, "responder": rErr} {
		if !errors.Is(err, ErrHandshakeKEM) {
			t.Errorf("no common suite: %s ended with %v, want ErrHandshakeKEM", side, err)
		}
		if handshakePenalised(err) {
			t.Errorf("no common suite: the %s would charge its peer", side)
		}
	}
}

// Someone on the path answers the initiator's hello with a forged "I accept
// only the plain suite" and then relays. The responder's signed reply names
// what it really accepts, so the initiator sees that its preferred suite was
// available and refuses: nobody can talk a node down to a weaker suite it
// did not have to use.
func TestForgedSuiteHintIsRefused(t *testing.T) {
	all := suitesForTest(t, hybridSuite, plainSuite)
	a, b := newTestIdentity(t), newTestIdentity(t)
	ia, ib := net.Pipe() // initiator <-> attacker
	ra, rb := net.Pipe() // attacker <-> responder
	for _, c := range []net.Conn{ia, ib, ra, rb} {
		defer c.Close()
	}
	go func() {
		if _, err := readFrame(ib, maxHandshakeWire); err != nil { // the hybrid hello: dropped
			return
		}
		if err := writeFrame(ib, encodeKEMHint(plainSuite)); err != nil {
			return
		}
		go io.Copy(ra, ib)
		io.Copy(ib, ra)
	}()
	rDone := make(chan error, 1)
	go func() {
		_, _, err := handshakeResponderWith(rb, b, NonceTopic, all)
		rb.Close()
		rDone <- err
	}()
	_, _, err := handshakeInitiatorWith(ia, a, NonceTopic, all)
	ia.Close()
	if !errors.Is(err, ErrHandshakeKEM) {
		t.Fatalf("the initiator accepted the plain suite after a forged hint: %v", err)
	}
	if handshakePenalised(err) {
		t.Fatal("a downgrade attempt on the path charges the honest responder")
	}
	if rErr := <-rDone; rErr == nil {
		t.Fatal("the responder completed a handshake the initiator refused")
	}
}

// The room a frame leaves the node's key and signature does not depend on
// the suite: whatever the KEM part weighs, the consensus bounds of a primary
// scheme (common.MaxPrimaryPubKeyHandshakeBytes / ...SchemeHandshakeBytes)
// fit exactly and one byte more does not.
func TestIdentityRoomIsTheSameForEverySuite(t *testing.T) {
	for _, s := range suitesForTest(t, hybridSuite, plainSuite) {
		msg1 := func(pub int) (total, name, kem int) {
			m := encodeHello(NonceTopic, [8]byte{1}, s.name, longestSchemeName, bytes.Repeat([]byte{7}, pub), make([]byte, 32), make([]byte, s.pubLen))
			return len(m), len(s.name), s.pubLen
		}
		if !helloWithinFrame(msg1(common.MaxPrimaryPubKeyHandshakeBytes)) || helloWithinFrame(msg1(common.MaxPrimaryPubKeyHandshakeBytes+1)) {
			t.Errorf("%s: msg1 does not fit exactly a %d-byte key", s.name, common.MaxPrimaryPubKeyHandshakeBytes)
		}
		list := hybridSuite + "," + plainSuite
		msg2 := func(pub, sig int) (total, ct, l int) {
			m := encodeResponse(longestSchemeName, bytes.Repeat([]byte{7}, pub), make([]byte, 32), make([]byte, s.ctLen), list,
				append([]byte{0}, bytes.Repeat([]byte{9}, sig)...))
			return len(m), s.ctLen, len(list)
		}
		for _, pub := range []int{32, 897, common.MaxPrimaryPubKeyHandshakeBytes} {
			sig := common.MaxPrimarySchemeHandshakeBytes - pub
			if !responseWithinFrame(msg2(pub, sig)) || responseWithinFrame(msg2(pub, sig+1)) {
				t.Errorf("%s: msg2 does not fit exactly key %d + signature %d", s.name, pub, sig)
			}
		}
	}
}

// Final review 2: a frame larger than any accepted suite can need is refused
// as oversized - the charged refusal - whatever it holds, and a KEM key or
// ciphertext padded beyond its suite's length buys no room.
func TestOversizedHandshakeFramesAreStillCharged(t *testing.T) {
	all := suitesForTest(t, hybridSuite, plainSuite)
	self, peer := newTestIdentity(t), newTestIdentity(t)
	respond := func(payload []byte) error {
		ca, cb := net.Pipe()
		defer ca.Close()
		defer cb.Close()
		go func() {
			_ = writeFrame(ca, payload)
			io.Copy(io.Discard, ca)
		}()
		_, _, err := handshakeResponderWith(cb, self, NonceTopic, all)
		return err
	}
	junk := bytes.Repeat([]byte{0xAB}, helloFrameCap(all)+1)
	if err := respond(junk); !errors.Is(err, ErrHandshakeFrameTooLarge) || !handshakePenalised(err) {
		t.Fatalf("a %d-byte junk hello: %v, want the charged oversize refusal", len(junk), err)
	}
	if helloFrameCap(all) > maxHandshakeFrame+8*1024 {
		t.Fatalf("the hello cap is %d bytes: far more than the suites need", helloFrameCap(all))
	}
	// A hybrid hello whose KEM key is padded: malformed, and its padding is
	// not subtracted from the frame - it cannot carry an oversized identity.
	h := all[0]
	padded := encodeHello(NonceTopic, ourNetTag(t), h.name, peer.Scheme, peer.PubKey, make([]byte, 32), make([]byte, h.pubLen+100))
	if err := respond(padded); !errors.Is(err, ErrHandshakeMalformed) {
		t.Fatalf("a padded KEM key: %v, want malformed", err)
	}
	big := encodeHello(NonceTopic, ourNetTag(t), h.name, longestSchemeName,
		bytes.Repeat([]byte{7}, common.MaxPrimaryPubKeyHandshakeBytes+1), make([]byte, 32), make([]byte, h.pubLen))
	if err := respond(big); !errors.Is(err, ErrHandshakeFrameTooLarge) {
		t.Fatalf("a key one byte over the primary bound under the hybrid: %v, want oversize", err)
	}
	long := encodeHello(NonceTopic, ourNetTag(t), strings.Repeat("K", 5000), peer.Scheme, peer.PubKey, make([]byte, 32), make([]byte, 32))
	if err := respond(long); err == nil || len(err.Error()) > 600 {
		t.Fatalf("a 5,000-byte suite name: error of %d bytes (it is logged)", len(fmt.Sprint(err)))
	}
}

// Final review 3: a P2P_KEMS setting that leaves no suite takes every link
// down, the node's own self-nonce link included - the node says so and stops
// at start instead of running without peers and without its own blocks.
func TestNoKEMSuiteIsAStartUpError(t *testing.T) {
	if err := kemSuitesRefusal(nil, "NO-SUCH"); err == nil || !strings.Contains(err.Error(), "P2P_KEMS") {
		t.Fatalf("no suite from a setting: %v", err)
	}
	if err := kemSuitesRefusal(nil, ""); err == nil || !strings.Contains(err.Error(), "liboqs") {
		t.Fatalf("no suite from the build: %v", err)
	}
	if err := kemSuitesRefusal(suitesForTest(t, plainSuite), "x"); err != nil {
		t.Fatalf("a usable list refused: %v", err)
	}
}

// Final review 1: the frames and the transcript differ from handshake
// version 3's, so the version byte, the transcript tag and the key
// derivation label differ too - an older node is refused as "another
// version", never misread (and charged) as a bad signature.
func TestHandshakeVersionFollowsTheWireChange(t *testing.T) {
	if handshakeVersion != 4 || handshakeTranscriptTag != "QWID-P2P-HS-v4" || string(handshakeEncInfo) != "QWID-P2P-ENC-v4" {
		t.Fatalf("version %d, tag %q, label %q", handshakeVersion, handshakeTranscriptTag, handshakeEncInfo)
	}
	self, peer := newTestIdentity(t), newTestIdentity(t)
	old := encodeHello(NonceTopic, ourNetTag(t), plainSuite, peer.Scheme, peer.PubKey, make([]byte, 32), make([]byte, 1184))
	old[4] = 3
	err := respondTo(t, self, NonceTopic, old)
	if !errors.Is(err, ErrHandshakeVersion) || handshakePenalised(err) {
		t.Fatalf("a version 3 hello: %v, want the uncharged version refusal", err)
	}
}
