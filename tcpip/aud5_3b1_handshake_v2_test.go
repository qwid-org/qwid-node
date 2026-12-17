package tcpip

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
)

// Stage 3B task 1: handshake v2 (KEYS-05, GENESIS-05).

var ip198 = [4]byte{198, 51, 100, 41}

// countingIdentity wraps a test identity and counts its signatures.
func countingIdentity(t *testing.T) (HandshakeIdentity, *atomic.Int64) {
	t.Helper()
	id := newTestIdentity(t)
	var n atomic.Int64
	inner := id.Sign
	id.Sign = func(d []byte) ([]byte, error) {
		n.Add(1)
		return inner(d)
	}
	return id, &n
}

// withLocalIdentity makes the node's own handshake identity id for one test.
func withLocalIdentity(t *testing.T, id HandshakeIdentity) {
	t.Helper()
	saved := localHandshakeIdentity
	localHandshakeIdentity = func() (HandshakeIdentity, error) { return id, nil }
	t.Cleanup(func() { localHandshakeIdentity = saved })
}

func ourNetTag(t *testing.T) [8]byte {
	t.Helper()
	n, err := networkTag()
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func otherNetTag() [8]byte {
	var n [8]byte
	copy(n[:], []byte{0xBA, 0xD0, 0x7A, 0x60, 1, 2, 3, 4})
	return n
}

// kemPubForTest is a fresh public part of the suite this node offers.
func kemPubForTest(t *testing.T) []byte {
	t.Helper()
	suites := acceptedKEMSuites()
	if len(suites) == 0 {
		t.Skip("no KEM suite in this liboqs build")
	}
	k, err := suites[0].generate()
	if err != nil {
		t.Fatal(err)
	}
	defer k.clean()
	return k.pub
}

// handshakeTranscript is the transcript with an empty suite list: the
// binding tests vary the other fields.
func handshakeTranscript(role byte, topic [2]byte, kem string, nonceI, nonceR, kemPubI, kemCt []byte, idI, idR common.Address) []byte {
	return transcriptWithList(role, topic, kem, "", nonceI, nonceR, kemPubI, kemCt, idI, idR)
}

// v1Hello is a stage-3A (v1) msg1 body: LB(pub) || nonceI(32) || LB(kemPubI).
func v1Hello(pub, kemPub []byte) []byte {
	b := common.BytesToLenAndBytes(pub)
	b = append(b, bytes.Repeat([]byte{0x11}, handshakeNonceLen)...)
	return append(b, common.BytesToLenAndBytes(kemPub)...)
}

// respondTo runs HandshakeResponder on one end of a pipe after writing
// payload as msg1 from the other, and returns the responder's error.
func respondTo(t *testing.T, self HandshakeIdentity, topic [2]byte, payload []byte) error {
	t.Helper()
	ca, cb := net.Pipe()
	defer ca.Close()
	defer cb.Close()
	go func() {
		_ = writeFrame(ca, payload)
		io.Copy(io.Discard, ca)
	}()
	_, _, err := HandshakeResponder(cb, self, topic)
	return err
}

func TestHandshakeV2RoundTripEveryTopic(t *testing.T) {
	a := newTestIdentity(t)
	b := newTestIdentity(t)
	for _, topic := range [][2]byte{NonceTopic, TransactionTopic, SyncTopic, SelfNonceTopic} {
		ini, resp := a, b
		if topic == SelfNonceTopic {
			resp = a // the self-nonce link: this node at both ends
		}
		ca, cb := net.Pipe()
		var rAddr common.Address
		var rKeys *SessionKeys
		var rErr error
		done := make(chan struct{})
		go func() { rAddr, rKeys, rErr = HandshakeResponder(cb, resp, topic); close(done) }()
		iAddr, iKeys, iErr := HandshakeInitiator(ca, ini, topic)
		<-done
		if iErr != nil || rErr != nil {
			t.Fatalf("%s: init=%v resp=%v", topic, iErr, rErr)
		}
		if iAddr != resp.Address || rAddr != ini.Address {
			t.Fatalf("%s: wrong peer ids learned", topic)
		}
		ei, err := newEncryptedConn(ca, iKeys)
		if err != nil {
			t.Fatal(err)
		}
		er, err := newEncryptedConn(cb, rKeys)
		if err != nil {
			t.Fatal(err)
		}
		msg := []byte("record for " + string(topic[:]))
		go ei.Write(msg)
		got := make([]byte, len(msg))
		er.SetReadDeadline(time.Now().Add(3 * time.Second))
		if _, err := io.ReadFull(er, got); err != nil || !bytes.Equal(got, msg) {
			t.Fatalf("%s: record did not cross: %q %v", topic, got, err)
		}
		ca.Close()
		cb.Close()
	}
}

func TestHandshakeTranscriptV2Layout(t *testing.T) {
	nI := bytes.Repeat([]byte{0xA1}, 32)
	nR := bytes.Repeat([]byte{0xB2}, 32)
	kp := bytes.Repeat([]byte{0xC3}, 7)
	kc := bytes.Repeat([]byte{0xD4}, 9)
	var a, b common.Address
	a.ByteValue[0], b.ByteValue[0] = 0xAA, 0xBB
	a.ByteValue[19], b.ByteValue[19] = 0x01, 0x02

	var want []byte
	want = append(want, 0, 0, 0, 14)
	want = append(want, "QWID-P2P-HS-v4"...)
	want = append(want, 'I', 'N', 'N')
	want = append(want, 0, 0, 0, 10)
	want = append(want, "ML-KEM-768"...)
	want = append(want, 0, 0, 0, 0) // the responder's suite list (empty here)
	want = append(want, nI...)
	want = append(want, nR...)
	want = append(want, 0, 0, 0, 7)
	want = append(want, kp...)
	want = append(want, 0, 0, 0, 9)
	want = append(want, kc...)
	want = append(want, a.ByteValue[:]...)
	want = append(want, b.ByteValue[:]...)

	got := handshakeTranscript('I', NonceTopic, "ML-KEM-768", nI, nR, kp, kc, a, b)
	if !bytes.Equal(got, want) {
		t.Fatalf("transcript\n got %x\nwant %x", got, want)
	}
	for name, other := range map[string][]byte{
		"role R":   handshakeTranscript('R', NonceTopic, "ML-KEM-768", nI, nR, kp, kc, a, b),
		"topic T":  handshakeTranscript('I', TransactionTopic, "ML-KEM-768", nI, nR, kp, kc, a, b),
		"kem":      handshakeTranscript('I', NonceTopic, "Kyber768", nI, nR, kp, kc, a, b),
		"ids swap": handshakeTranscript('I', NonceTopic, "ML-KEM-768", nI, nR, kp, kc, b, a),
	} {
		if bytes.Equal(got, other) {
			t.Fatalf("transcript does not depend on %s", name)
		}
	}
}

func TestHelloRefusedBeforeKEMWork(t *testing.T) {
	self, signs := countingIdentity(t)
	foreign := newTestIdentity(t)
	kp := kemPubForTest(t)
	nI := bytes.Repeat([]byte{0x22}, handshakeNonceLen)
	net0 := ourNetTag(t)
	good := func(topic [2]byte, netTag [8]byte, kem string, pub []byte) []byte {
		return encodeHello(topic, netTag, kem, foreign.Scheme, pub, nI, kp)
	}
	magic1 := good(NonceTopic, net0, kemAlg, foreign.PubKey)
	copy(magic1, "QWP1")
	ver3 := good(NonceTopic, net0, kemAlg, foreign.PubKey)
	ver3[4] = handshakeVersion + 1 // a version this build does not speak
	cut := good(NonceTopic, net0, kemAlg, foreign.PubKey)[:4+1+2+8]

	cases := []struct {
		name     string
		listener [2]byte
		msg1     []byte
		want     error
	}{
		{"v1 hello", NonceTopic, v1Hello(foreign.PubKey, kp), ErrHandshakeVersion},
		{"magic QWP1", NonceTopic, magic1, ErrHandshakeVersion},
		{"version 4", NonceTopic, ver3, ErrHandshakeVersion},
		{"short", NonceTopic, []byte("QWP2"), ErrHandshakeVersion},
		{"topic T on N", NonceTopic, good(TransactionTopic, net0, kemAlg, foreign.PubKey), ErrHandshakeTopic},
		{"other network", NonceTopic, good(NonceTopic, otherNetTag(), kemAlg, foreign.PubKey), ErrHandshakeNetwork},
		{"100-byte key", NonceTopic, good(NonceTopic, net0, kemAlg, bytes.Repeat([]byte{7}, 100)), ErrHandshakeMalformed},
		{"our own key on N", NonceTopic, good(NonceTopic, net0, kemAlg, self.PubKey), ErrHandshakeSelf},
		{"foreign key on SS", SelfNonceTopic, good(SelfNonceTopic, net0, kemAlg, foreign.PubKey), ErrHandshakeNotSelf},
		{"cut after netTag", NonceTopic, cut, ErrHandshakeMalformed},
	}
	if kemAlg == "ML-KEM-768" {
		cases = append(cases, struct {
			name     string
			listener [2]byte
			msg1     []byte
			want     error
		}{"kem Kyber768", NonceTopic, good(NonceTopic, net0, "Kyber768", foreign.PubKey), ErrHandshakeKEM})
	}
	for _, c := range cases {
		before := kemEncapsulations.Load()
		err := respondTo(t, self, c.listener, c.msg1)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
		if kemEncapsulations.Load() != before {
			t.Errorf("%s: KEM encapsulation before the refusal", c.name)
		}
		if signs.Load() != 0 {
			t.Errorf("%s: responder signed before the refusal", c.name)
		}
		if handshakePenalised(err) {
			t.Errorf("%s: refusal charges the peer", c.name)
		}
	}
}

// v1Responder is the stage-3A responder's reading of msg1 (handshake.go
// before 3B): frame length capped at 16 KiB, then LB(pub) || nonce ||
// LB(kemPub). It returns the error text v1 would log.
func v1Responder(frame []byte) error {
	n := binary.BigEndian.Uint32(frame[:4])
	if n > maxHandshakeFrame {
		return fmt.Errorf("handshake: frame length %d exceeds max %d", n, maxHandshakeFrame)
	}
	body := frame[4:]
	_, rest, err := common.BytesWithLenToBytes(body)
	if err != nil || len(rest) < handshakeNonceLen {
		return fmt.Errorf("handshake: malformed initiator hello")
	}
	return nil
}

// v1Bans is stage 3A's isHandshakeProtocolViolation.
func v1Bans(err error) bool {
	m := err.Error()
	return strings.Contains(m, "signature invalid") || strings.Contains(m, "frame length") && strings.Contains(m, "exceeds")
}

// Review Focus 1: neither side bans the other across the flag day.
func TestV1AndV2NeverBanEachOther(t *testing.T) {
	withListenerWallet(t)
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	fakeBanClock(t, common.GetCurrentTimeStampInSecond())
	kp := kemPubForTest(t)
	foreign := newTestIdentity(t)

	// (a) a v1 initiator against a v2 responder.
	c, res := acceptOne(t, NonceTopic, ip198)
	if err := writeFrame(c, v1Hello(foreign.PubKey, kp)); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-res:
		if !errors.Is(err, ErrHandshakeVersion) {
			t.Fatalf("v1 hello: err = %v, want ErrHandshakeVersion", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("v1 hello not refused")
	}
	if IsIPBanned(ip198) {
		t.Fatal("a v1 peer was banned by the v2 node")
	}
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	if n, err := c.Read(make([]byte, 1)); n != 0 || err == nil {
		t.Fatal("the v2 node answered a v1 hello instead of closing")
	}

	// (b) a v2 initiator against a v1 responder: msg1 for the largest key
	// (MAYO-5 size) fits the frame cap, and the v1 parser reads its magic as
	// an impossible length: "malformed", never a ban string.
	big := bytes.Repeat([]byte{9}, 5554)
	body := encodeHello(NonceTopic, ourNetTag(t), kemAlg, "MAYO-5", big, bytes.Repeat([]byte{1}, 32), kp)
	if len(body) > maxHandshakeFrame {
		t.Fatalf("v2 msg1 of %d bytes exceeds the frame cap", len(body))
	}
	if binary.BigEndian.Uint32(body[:4]) <= uint32(len(body)-4) {
		t.Fatal("a v1 parser would read v2's prelude as a valid length")
	}
	if _, _, err := common.BytesWithLenToBytes(body); err == nil {
		t.Fatal("a v1 parser accepts the v2 msg1 body")
	}
	frame := append(make([]byte, 4), body...)
	binary.BigEndian.PutUint32(frame, uint32(len(body)))
	v1err := v1Responder(frame)
	if v1err == nil || v1Bans(v1err) {
		t.Fatalf("a v1 responder judges v2's msg1 as %v (ban: %v)", v1err, v1err != nil && v1Bans(v1err))
	}
}

// Review Focus 1: a peer of another network is refused without a charge
// and before any signature.
func TestWrongNetworkRefusedUncharged(t *testing.T) {
	withListenerWallet(t)
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	fakeBanClock(t, common.GetCurrentTimeStampInSecond())
	self, signs := countingIdentity(t)
	withLocalIdentity(t, self)
	kp := kemPubForTest(t)
	peer := newTestIdentity(t)
	c, res := acceptOne(t, NonceTopic, ip198)
	if err := writeFrame(c, encodeHello(NonceTopic, otherNetTag(), kemAlg, peer.Scheme, peer.PubKey, bytes.Repeat([]byte{3}, 32), kp)); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-res:
		if !errors.Is(err, ErrHandshakeNetwork) {
			t.Fatalf("err = %v, want ErrHandshakeNetwork", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("not refused")
	}
	if IsIPBanned(ip198) {
		t.Fatal("a peer of another network was banned")
	}
	if signs.Load() != 0 {
		t.Fatal("the responder signed for a peer of another network")
	}
}

func TestReflectionRefused(t *testing.T) {
	victim, signs := countingIdentity(t)
	kp := kemPubForTest(t)

	// (a) the victim's own key presented on N: refused before KEM work.
	before := kemEncapsulations.Load()
	err := respondTo(t, victim, NonceTopic, encodeHello(NonceTopic, ourNetTag(t), kemAlg, victim.Scheme, victim.PubKey, bytes.Repeat([]byte{4}, 32), kp))
	if !errors.Is(err, ErrHandshakeSelf) || kemEncapsulations.Load() != before || signs.Load() != 0 {
		t.Fatalf("reflection on N: err=%v encaps=%d signs=%d", err, kemEncapsulations.Load()-before, signs.Load())
	}

	// (b) on SS the victim's key is allowed, but its own msg2 signature
	// returned as msg3 does not verify: the role differs.
	ca, cb := net.Pipe()
	defer ca.Close()
	defer cb.Close()
	res := make(chan error, 1)
	go func() { _, _, err := HandshakeResponder(cb, victim, SelfNonceTopic); res <- err }()
	if err := writeFrame(ca, encodeHello(SelfNonceTopic, ourNetTag(t), kemAlg, victim.Scheme, victim.PubKey, bytes.Repeat([]byte{5}, 32), kp)); err != nil {
		t.Fatal(err)
	}
	m2, err := readFrame(ca, maxHandshakeFrame)
	if err != nil {
		t.Fatal(err)
	}
	_, afterName, _ := common.BytesWithLenToBytes(m2) // msg2: LB(scheme) first (version 3)
	_, rest, _ := common.BytesWithLenToBytes(afterName)
	_, rest2, _ := common.BytesWithLenToBytes(rest[handshakeNonceLen:])
	sigR, _, err := common.BytesWithLenToBytes(rest2)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeFrame(ca, common.BytesToLenAndBytes(sigR)); err != nil {
		t.Fatal(err)
	}
	if err := <-res; !errors.Is(err, ErrHandshakeSignature) {
		t.Fatalf("reflected msg2 signature as msg3: err = %v, want ErrHandshakeSignature", err)
	}
}

func TestSignatureBindsChainTagRoleTopicIDs(t *testing.T) {
	id := newTestIdentity(t)
	nI := bytes.Repeat([]byte{1}, 32)
	nR := bytes.Repeat([]byte{2}, 32)
	kp := bytes.Repeat([]byte{3}, 16)
	kc := bytes.Repeat([]byte{4}, 16)
	var other common.Address
	other.ByteValue[0] = 0x55
	tr := handshakeTranscript('R', NonceTopic, "ML-KEM-768", nI, nR, kp, kc, other, id.Address)
	sig, err := signTranscript(id, tr)
	if err != nil {
		t.Fatal(err)
	}
	if !verifyPeer(tr, sig, id.Scheme, id.PubKey) {
		t.Fatal("a valid transcript signature does not verify")
	}
	var idR2 common.Address
	idR2.ByteValue[0] = 0x66
	for name, tr2 := range map[string][]byte{
		"role":  handshakeTranscript('I', NonceTopic, "ML-KEM-768", nI, nR, kp, kc, other, id.Address),
		"topic": handshakeTranscript('R', SyncTopic, "ML-KEM-768", nI, nR, kp, kc, other, id.Address),
		"idR":   handshakeTranscript('R', NonceTopic, "ML-KEM-768", nI, nR, kp, kc, other, idR2),
		"kem":   handshakeTranscript('R', NonceTopic, "Kyber768", nI, nR, kp, kc, other, id.Address),
	} {
		if verifyPeer(tr2, sig, id.Scheme, id.PubKey) {
			t.Fatalf("the signature verifies with another %s", name)
		}
	}
	common.SetChainTagForTest(t, [32]byte{0x0F, 0xFE})
	if verifyPeer(tr, sig, id.Scheme, id.PubKey) {
		t.Fatal("the signature verifies under another ChainTag")
	}
}

func TestSessionKeysDependOnTranscript(t *testing.T) {
	ss := bytes.Repeat([]byte{8}, 32)
	nI := bytes.Repeat([]byte{1}, 32)
	nR := bytes.Repeat([]byte{2}, 32)
	var a, b common.Address
	a.ByteValue[0], b.ByteValue[0] = 1, 2
	salt := func(topic [2]byte) []byte {
		h, err := common.CalcHashToByte(handshakeTranscript(0, topic, "ML-KEM-768", nI, nR, nI, nR, a, b))
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	k1, err := deriveSessionKeys(ss, salt(NonceTopic), true)
	if err != nil {
		t.Fatal(err)
	}
	k2, err := deriveSessionKeys(ss, salt(SyncTopic), true)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(k1.WriteKey, k2.WriteKey) || bytes.Equal(k1.ReadKey, k2.ReadKey) {
		t.Fatal("session keys do not depend on the topic in the transcript")
	}
}

func TestHandshakeChargesOnlySignatureAndOversize(t *testing.T) {
	withListenerWallet(t)
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	fakeBanClock(t, common.GetCurrentTimeStampInSecond())
	kp := kemPubForTest(t)
	wait := func(res <-chan error) error {
		select {
		case err := <-res:
			return err
		case <-time.After(handshakeTimeout + 5*time.Second):
			t.Fatal("handshake did not end")
			return nil
		}
	}
	bansOf := func(ip [4]byte) int {
		bannedIPMutex.RLock()
		defer bannedIPMutex.RUnlock()
		return banHistory[ip].level
	}

	// A bad msg3 signature: an initiator whose signer lies.
	liar := newTestIdentity(t)
	honestSign := liar.Sign
	liar.Sign = func(d []byte) ([]byte, error) {
		s, err := honestSign(d)
		if err == nil {
			s[len(s)-1] ^= 0xFF
		}
		return s, err
	}
	ipSig := [4]byte{198, 51, 100, 51}
	c, res := acceptOne(t, NonceTopic, ipSig)
	HandshakeInitiator(c, liar, NonceTopic)
	if err := wait(res); !errors.Is(err, ErrHandshakeSignature) {
		t.Fatalf("bad signature: err = %v", err)
	}
	if !IsIPBanned(ipSig) || bansOf(ipSig) != 1 {
		t.Fatalf("bad signature: banned=%v level=%d, want one ban", IsIPBanned(ipSig), bansOf(ipSig))
	}

	// An oversized frame header.
	ipBig := [4]byte{198, 51, 100, 52}
	c, res = acceptOne(t, NonceTopic, ipBig)
	hdr := make([]byte, 4)
	binary.BigEndian.PutUint32(hdr, maxHandshakeWire+1)
	c.Write(hdr)
	if err := wait(res); !errors.Is(err, ErrHandshakeFrameTooLarge) {
		t.Fatalf("oversized frame: err = %v", err)
	}
	if !IsIPBanned(ipBig) || bansOf(ipBig) != 1 {
		t.Fatalf("oversized frame: banned=%v level=%d, want one ban", IsIPBanned(ipBig), bansOf(ipBig))
	}

	peer := newTestIdentity(t)
	for i, tc := range []struct {
		name string
		msg1 []byte
	}{
		{"v1 hello", v1Hello(peer.PubKey, kp)},
		{"wrong topic", encodeHello(SyncTopic, ourNetTag(t), kemAlg, peer.Scheme, peer.PubKey, bytes.Repeat([]byte{6}, 32), kp)},
		{"closes after msg1", encodeHello(NonceTopic, ourNetTag(t), kemAlg, peer.Scheme, peer.PubKey, bytes.Repeat([]byte{6}, 32), kp)},
	} {
		ip := [4]byte{198, 51, 100, byte(60 + i)}
		c, res := acceptOne(t, NonceTopic, ip)
		if err := writeFrame(c, tc.msg1); err != nil {
			t.Fatal(err)
		}
		c.Close()
		err := wait(res)
		if err == nil {
			t.Fatalf("%s: accepted", tc.name)
		}
		if IsIPBanned(ip) || bansOf(ip) != 0 {
			t.Fatalf("%s: charged (%v)", tc.name, err)
		}
	}
}

func TestHandshakeWithoutChainTagSignsNothing(t *testing.T) {
	common.ClearChainTagForTest(t)
	ini, iSigns := countingIdentity(t)
	resp, rSigns := countingIdentity(t)

	// The responder reads nothing: a write to it finds no reader.
	ca, cb := net.Pipe()
	defer ca.Close()
	defer cb.Close()
	_, _, err := HandshakeResponder(cb, resp, NonceTopic)
	if !errors.Is(err, ErrHandshakeNoChainTag) {
		t.Fatalf("responder: err = %v", err)
	}
	ca.SetWriteDeadline(time.Now().Add(200 * time.Millisecond))
	if _, err := ca.Write([]byte{1}); err == nil {
		t.Fatal("the responder read the hello without a ChainTag")
	}

	// The initiator writes nothing.
	ca2, cb2 := net.Pipe()
	defer ca2.Close()
	defer cb2.Close()
	_, _, err = HandshakeInitiator(ca2, ini, NonceTopic)
	if !errors.Is(err, ErrHandshakeNoChainTag) {
		t.Fatalf("initiator: err = %v", err)
	}
	cb2.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	if n, _ := cb2.Read(make([]byte, 1)); n != 0 {
		t.Fatal("the initiator wrote a hello without a ChainTag")
	}
	if iSigns.Load() != 0 || rSigns.Load() != 0 {
		t.Fatal("a handshake without a ChainTag signed")
	}
}

// Review Focus 2: the node's own self-nonce link comes up under the self
// rule and carries a message; a banned source address is still admitted
// on SS (R20) and our own key is accepted there.
func TestOwnSelfNonceLinkUnderV2(t *testing.T) {
	withListenerWallet(t)
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	withSelfNonceIP(t, [4]byte{127, 0, 0, 1})
	fakeBanClock(t, common.GetCurrentTimeStampInSecond())
	connRateMutex.Lock()
	delete(connRate, [4]byte{127, 0, 0, 1})
	connRateMutex.Unlock()

	l, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	setPortForTest(t, SelfNonceTopic, l.Addr().(*net.TCPAddr).Port)
	go func() {
		for {
			if _, err := Accept(SelfNonceTopic, l); err != nil && strings.Contains(err.Error(), "use of closed") {
				return
			}
		}
	}()

	recv := make(chan []byte, 8)
	done := make(chan struct{})
	go func() { StartNewConnection([4]byte{127, 0, 0, 1}, recv, SelfNonceTopic); close(done) }()
	t.Cleanup(func() {
		PeersMutex.Lock()
		for _, m := range []map[[2]byte]map[[4]byte]net.Conn{tcpConnections, outboundConns, acceptedConnections} {
			for _, c := range m[SelfNonceTopic] {
				CloseAndRemoveConnection(c)
			}
		}
		PeersMutex.Unlock()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
	})
	self := [4]byte{127, 0, 0, 1}
	deadline := time.Now().Add(5 * time.Second)
	for {
		// The link is ready once its ACCEPTED end is the send path: the dial
		// end registers first and is the send path until then, and what is
		// written to it goes to the accept side's reader, not to recv.
		PeersMutex.RLock()
		send, sending := tcpConnections[SelfNonceTopic][self]
		accepted, isAccepted := acceptedConnections[SelfNonceTopic][self]
		_, reading := outboundConns[SelfNonceTopic][self]
		PeersMutex.RUnlock()
		if sending && reading && isAccepted && send == accepted {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("own self-nonce link not registered: send=%v read=%v accepted end sends=%v", sending, reading, isAccepted && send == accepted)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if selfNonceLinkNeedsDial() {
		t.Fatal("the supervisor would re-dial a live self-nonce link")
	}
	// It carries a message: sent to ourselves, read back on the dial end.
	payload := []byte("own nonce over v2")
	if dispatch(SelfNonceTopic, append(self[:], payload...)) == nil {
		t.Fatal("no send path on the self-nonce link")
	}
	select {
	case m := <-recv:
		if !bytes.Contains(m, payload) {
			t.Fatalf("self-nonce link delivered %q", m)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a message sent on the self-nonce link did not arrive")
	}

	// R20: a banned source address on SS, our own key accepted.
	BanIP(ip198)
	if !IsIPBanned(ip198) {
		t.Fatal("setup: source not banned")
	}
	if !admitInbound(SelfNonceTopic, ip198) {
		t.Fatal("a banned source refused on the self-nonce topic")
	}
	me, err := activeWalletIdentity()
	if err != nil {
		t.Fatal(err)
	}
	c, res := acceptOne(t, SelfNonceTopic, ip198)
	if _, _, err := HandshakeInitiator(c, me, SelfNonceTopic); err != nil {
		t.Fatalf("own key on SS from a banned address: %v", err)
	}
	if err := <-res; err != nil {
		t.Fatalf("own self-nonce link from a banned address refused: %v", err)
	}
	if !HasConnection(SelfNonceTopic, ip198) {
		t.Fatal("own self-nonce link from a banned address not published")
	}
}

// The refusal log keeps at most maxHandshakeRefusalLogEntries sources and
// logs one line per source per interval.
func TestHandshakeRefusalLogBounded(t *testing.T) {
	handshakeRefusalMu.Lock()
	saved, savedNow := handshakeRefusalLogged, handshakeRefusalNow
	handshakeRefusalLogged = map[handshakeRefusalKey]time.Time{}
	now := time.Unix(1_000_000, 0)
	handshakeRefusalNow = func() time.Time { return now }
	handshakeRefusalMu.Unlock()
	t.Cleanup(func() {
		handshakeRefusalMu.Lock()
		handshakeRefusalLogged, handshakeRefusalNow = saved, savedNow
		handshakeRefusalMu.Unlock()
	})
	ip := [4]byte{203, 0, 113, 1}
	if !shouldLogHandshakeRefusal(ip, "transport") || shouldLogHandshakeRefusal(ip, "transport") {
		t.Fatal("a source must be logged once per interval")
	}
	for i := 0; i < 2*maxHandshakeRefusalLogEntries; i++ {
		shouldLogHandshakeRefusal([4]byte{10, byte(i >> 16), byte(i >> 8), byte(i)}, "transport")
	}
	handshakeRefusalMu.Lock()
	n := len(handshakeRefusalLogged)
	handshakeRefusalMu.Unlock()
	if n > maxHandshakeRefusalLogEntries {
		t.Fatalf("refusal log holds %d sources, bound %d", n, maxHandshakeRefusalLogEntries)
	}
	now = now.Add(handshakeRefusalLogInterval + time.Second)
	if !shouldLogHandshakeRefusal(ip, "transport") {
		t.Fatal("a source is logged again after the interval")
	}
}
