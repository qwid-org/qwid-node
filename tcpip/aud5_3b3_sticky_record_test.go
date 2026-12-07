package tcpip

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
)

// stickyRecords returns the wire bytes of one encrypted record per message,
// sealed under keys with the writer's running counter.
func stickyRecords(t *testing.T, keys *SessionKeys, msgs ...string) [][]byte {
	t.Helper()
	rec := &recordingConn{}
	ec, err := newEncryptedConn(rec, keys)
	if err != nil {
		t.Fatal(err)
	}
	var out [][]byte
	for _, m := range msgs {
		before := rec.buf.Len()
		if _, err := ec.Write([]byte(m)); err != nil {
			t.Fatal(err)
		}
		out = append(out, append([]byte(nil), rec.buf.Bytes()[before:]...))
	}
	return out
}

// stickyReader is an encrypted reader over one end of a pipe; the other end
// is the raw wire the test writes records onto.
func stickyReader(t *testing.T, keys *SessionKeys) (wire net.Conn, rc *encryptedConn) {
	t.Helper()
	w, r := net.Pipe()
	c, err := newEncryptedConn(r, keys)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close(); r.Close() })
	return w, c.(*encryptedConn)
}

func stickyKeys() *SessionKeys {
	k := make([]byte, 32)
	for i := range k {
		k[i] = byte(i + 1)
	}
	return &SessionKeys{WriteKey: k, ReadKey: k}
}

// assertBrokenWithoutReading checks that a Read on a broken connection
// returns want at once, reading nothing from the socket and leaving the
// record counter: a valid record offered on the wire stays unread.
func assertBrokenWithoutReading(t *testing.T, wire net.Conn, rc *encryptedConn, next []byte, want error) {
	t.Helper()
	ctr := rc.readCtr
	wrote := make(chan error, 1)
	go func() {
		wire.SetWriteDeadline(time.Now().Add(300 * time.Millisecond))
		_, err := wire.Write(next)
		wrote <- err
	}()
	rc.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 64)
	n, err := rc.Read(buf)
	if n != 0 || err != want {
		t.Fatalf("Read after the failure: %d bytes, %v; want 0 and the same error %v", n, err, want)
	}
	if rc.readCtr != ctr {
		t.Fatalf("the broken Read moved the record counter %d -> %d", ctr, rc.readCtr)
	}
	if werr := <-wrote; werr == nil {
		t.Fatal("the broken Read consumed the next record from the socket")
	}
}

// KEYS-06: a record that fails authentication breaks the connection for
// good - the following valid record is never read.
func TestCorruptRecordIsSticky(t *testing.T) {
	keys := stickyKeys()
	recs := stickyRecords(t, keys, "first", "second")
	wire, rc := stickyReader(t, keys)
	bad := append([]byte(nil), recs[0]...)
	bad[len(bad)-1] ^= 0x01 // one ciphertext (tag) byte flipped
	go wire.Write(bad)
	rc.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, err := rc.Read(make([]byte, 64))
	if !errors.Is(err, ErrRecordCorrupt) {
		t.Fatalf("flipped record: %v, want ErrRecordCorrupt", err)
	}
	assertBrokenWithoutReading(t, wire, rc, recs[1], err)
}

func TestBadLengthIsSticky(t *testing.T) {
	keys := stickyKeys()
	recs := stickyRecords(t, keys, "valid")
	wire, rc := stickyReader(t, keys)
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(maxRecordPayload+rc.readAEAD.Overhead()+1))
	go wire.Write(hdr[:])
	rc.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, err := rc.Read(make([]byte, 64))
	if !errors.Is(err, ErrRecordCorrupt) {
		t.Fatalf("bad length: %v, want ErrRecordCorrupt", err)
	}
	assertBrokenWithoutReading(t, wire, rc, recs[0], err)
}

// Review Focus 3: a read deadline inside a record is no failure; the rest of
// the record arriving later decrypts (S1-08 resume), and so does the next.
func TestTimeoutMidRecordThenGoodRead(t *testing.T) {
	keys := stickyKeys()
	for _, cut := range []int{2, 4, 10} { // inside the header, at its end, inside the ciphertext
		recs := stickyRecords(t, keys, "hello-record", "next")
		wire, rc := stickyReader(t, keys)
		go wire.Write(recs[0][:cut])
		rc.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
		buf := make([]byte, 64)
		_, err := rc.Read(buf)
		var ne net.Error
		if !errors.As(err, &ne) || !ne.Timeout() || errors.Is(err, ErrRecordCorrupt) {
			t.Fatalf("cut %d: %v, want a timeout that is not ErrRecordCorrupt", cut, err)
		}
		if rc.broken != nil {
			t.Fatalf("cut %d: a timeout broke the connection: %v", cut, rc.broken)
		}
		go func() {
			wire.Write(recs[0][cut:])
			wire.Write(recs[1])
		}()
		rc.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, err := rc.Read(buf)
		if err != nil || string(buf[:n]) != "hello-record" {
			t.Fatalf("cut %d: after the timeout %q, %v", cut, buf[:n], err)
		}
		n, err = rc.Read(buf)
		if err != nil || string(buf[:n]) != "next" {
			t.Fatalf("cut %d: second record %q, %v", cut, buf[:n], err)
		}
	}
}

func TestEOFNotSticky(t *testing.T) {
	keys := stickyKeys()
	// A clean close between records: io.EOF.
	wire, rc := stickyReader(t, keys)
	wire.Close()
	_, err := rc.Read(make([]byte, 8))
	if err != io.EOF || errors.Is(err, ErrRecordCorrupt) || rc.broken != nil {
		t.Fatalf("clean close: %v (broken %v), want io.EOF and not broken", err, rc.broken)
	}
	// A close inside a record: io.ErrUnexpectedEOF.
	recs := stickyRecords(t, keys, "half-sent")
	wire, rc = stickyReader(t, keys)
	go func() {
		wire.Write(recs[0][:9])
		wire.Close()
	}()
	_, err = rc.Read(make([]byte, 8))
	if err != io.ErrUnexpectedEOF || errors.Is(err, ErrRecordCorrupt) || rc.broken != nil {
		t.Fatalf("close mid-record: %v (broken %v), want io.ErrUnexpectedEOF and not broken", err, rc.broken)
	}
}

func TestReceiveWithinBadSentinel(t *testing.T) {
	keys := stickyKeys()
	recs := stickyRecords(t, keys, "x")
	wire, rc := stickyReader(t, keys)
	bad := append([]byte(nil), recs[0]...)
	bad[5] ^= 0xff
	go wire.Write(bad)
	if r := receiveWithin(rc, 2*time.Second); string(r) != "<-BAD->" {
		t.Fatalf("corrupt record: %q, want <-BAD->", r)
	}
	if r := receiveWithin(rc, 50*time.Millisecond); string(r) != "<-BAD->" {
		t.Fatalf("after the corrupt record: %q, want <-BAD-> again", r)
	}
	_, quiet := stickyReader(t, keys)
	if r := receiveWithin(quiet, 50*time.Millisecond); r != nil {
		t.Fatalf("timeout: %q, want nil", r)
	}
}

// junkRecord is a record of a valid length that does not authenticate.
func junkRecord() []byte {
	junk := make([]byte, 4+64)
	junk[3] = 64
	return junk
}

// startOutboundLifecycle runs StartNewConnection to 127.0.0.1 on topic and
// returns its receive channel and a channel closed when it returns.
func startOutboundLifecycle(topic [2]byte) (chan []byte, chan struct{}) {
	recv := make(chan []byte, 64)
	done := make(chan struct{})
	go func() { StartNewConnection([4]byte{127, 0, 0, 1}, recv, topic); close(done) }()
	return recv, done
}

func prepareLoopbackDial(t *testing.T, topic [2]byte) *net.TCPListener {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	setPortForTest(t, topic, l.Addr().(*net.TCPAddr).Port)
	connRateMutex.Lock()
	delete(connRate, [4]byte{127, 0, 0, 1})
	connRateMutex.Unlock()
	for len(ChanPeer) > 0 {
		<-ChanPeer
	}
	return l.(*net.TCPListener)
}

// waitChanPeer waits for a reconnect notification of want (topic ‖ ip),
// also one naming a peer handle whose transport address is want's ip.
func waitChanPeer(t *testing.T, want []byte, within time.Duration) {
	t.Helper()
	deadline := time.After(within)
	for {
		select {
		case d := <-ChanPeer:
			if bytes.Equal(d, want) {
				return
			}
			if len(d) == 6 && bytes.Equal(d[:2], want[:2]) {
				var h [4]byte
				copy(h[:], d[2:])
				if real, ok := RealIPForHandle(h); ok && bytes.Equal(real[:], want[2:]) {
					return
				}
			}
		case <-deadline:
			t.Fatalf("no ChanPeer notification %v", want)
		}
	}
}

func gotExit(recv chan []byte) bool {
	for {
		select {
		case m := <-recv:
			if string(m) == "EXIT" {
				return true
			}
		default:
			return false
		}
	}
}

// KEYS-06: a corrupt record ends the outbound lifecycle at once; the re-dial
// goes through discovery (ChanPeer, its cooldown), never the loop itself.
func TestOutboundLoopEndsOnCorruptRecord(t *testing.T) {
	withListenerWallet(t)
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	l := prepareLoopbackDial(t, NonceTopic)
	bannedIPMutex.Lock()
	_, bannedBefore := bannedIP[[4]byte{127, 0, 0, 1}]
	bannedIPMutex.Unlock()
	peer := newTestIdentity(t)
	served := make(chan net.Conn, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		if _, _, err := HandshakeResponder(c, peer, NonceTopic); err != nil {
			c.Close()
			return
		}
		c.Write(junkRecord())
		served <- c // kept open: no EOF reaches the dialer
	}()
	recv, done := startOutboundLifecycle(NonceTopic)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("a corrupt record did not end the outbound lifecycle")
	}
	select {
	case c := <-served:
		t.Cleanup(func() { c.Close() })
	case <-time.After(time.Second):
		t.Fatal("the responder did not serve")
	}
	if !gotExit(recv) {
		t.Fatal("no EXIT to the subscriber")
	}
	waitChanPeer(t, append(NonceTopic[:], 127, 0, 0, 1), time.Second)
	l.SetDeadline(time.Now().Add(time.Second))
	if c, err := l.Accept(); err == nil {
		c.Close()
		t.Fatal("the loop re-dialled in place after a corrupt record")
	}
	PeersMutex.RLock()
	left := len(tcpConnections[NonceTopic]) + len(outboundConns[NonceTopic])
	PeersMutex.RUnlock()
	if left != 0 {
		t.Fatalf("%d registrations left after the corrupt record", left)
	}
	bannedIPMutex.Lock()
	_, bannedAfter := bannedIP[[4]byte{127, 0, 0, 1}]
	bannedIPMutex.Unlock()
	if bannedAfter && !bannedBefore {
		t.Fatal("a corrupt record banned the peer")
	}
}

// The accepted loop closes its own connection on a corrupt record, also when
// another connection is stored under its key, and charges nobody.
func TestAcceptedLoopClosesOnCorruptRecord(t *testing.T) {
	isolateConnMaps(t)
	keys := stickyKeys()
	src := [4]byte{198, 51, 100, 33}
	wire, rc := stickyReader(t, keys)
	other, otherPeer := net.Pipe()
	t.Cleanup(func() { other.Close(); otherPeer.Close() })
	PeersMutex.Lock()
	tcpConnections[NonceTopic][src] = other
	acceptedConnections[NonceTopic][src] = other
	validPeersConnected[src] = common.ConnectionMaxTries
	PeersMutex.Unlock()
	go wire.Write(junkRecord())
	done := make(chan struct{})
	go func() { acceptedReceiveLoop(NonceTopic, src, src, common.Address{}, rc); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the accepted loop did not end on a corrupt record")
	}
	wire.SetWriteDeadline(time.Now().Add(time.Second))
	if _, err := wire.Write([]byte{1}); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("the corrupt connection is still open (write: %v)", err)
	}
	PeersMutex.RLock()
	stored := tcpConnections[NonceTopic][src]
	trust := validPeersConnected[src]
	PeersMutex.RUnlock()
	if stored != other {
		t.Fatal("the other connection under the key was removed")
	}
	if trust != common.ConnectionMaxTries {
		t.Fatalf("trust of the source changed to %d", trust)
	}
	if IsIPBanned(src) {
		t.Fatal("a corrupt record banned the source")
	}
}

// The self-nonce link: a corrupt record ends the lifecycle and the 3A
// supervisor sees the link down.
func TestSelfNonceCorruptRecordLetsSupervisorRedial(t *testing.T) {
	withListenerWallet(t)
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	withSelfNonceIP(t, [4]byte{127, 0, 0, 1})
	self, err := activeWalletIdentity()
	if err != nil {
		t.Fatal(err)
	}
	l := prepareLoopbackDial(t, SelfNonceTopic)
	served := make(chan net.Conn, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		if _, _, err := HandshakeResponder(c, self, SelfNonceTopic); err != nil {
			c.Close()
			return
		}
		c.Write(junkRecord())
		served <- c
	}()
	_, done := startOutboundLifecycle(SelfNonceTopic)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("a corrupt record did not end the self-nonce lifecycle")
	}
	select {
	case c := <-served:
		t.Cleanup(func() { c.Close() })
	case <-time.After(time.Second):
	}
	if !selfNonceLinkNeedsDial() {
		t.Fatal("the supervisor does not see the broken self-nonce link")
	}
	starts := 0
	tick := selfLinkSupervisorRun(t, func() { starts++ })
	tick()
	if starts != 1 {
		t.Fatalf("supervisor dialled %d times, want 1", starts)
	}
}

// Task 1 minor (1): a re-dial whose DialTCP fails unregisters the closed
// stream, so the self-nonce supervisor sees the link down.
func TestRedialDialFailureUnregistersOldStream(t *testing.T) {
	withListenerWallet(t)
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	withSelfNonceIP(t, [4]byte{127, 0, 0, 1})
	self, err := activeWalletIdentity()
	if err != nil {
		t.Fatal(err)
	}
	l := prepareLoopbackDial(t, SelfNonceTopic)
	served := make(chan net.Conn, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		if _, _, err := HandshakeResponder(c, self, SelfNonceTopic); err != nil {
			c.Close()
			return
		}
		served <- c
	}()
	_, done := startOutboundLifecycle(SelfNonceTopic)
	var c net.Conn
	select {
	case c = <-served:
		t.Cleanup(func() { c.Close() })
	case <-time.After(3 * time.Second):
		t.Fatal("handshake not served")
	}
	var ours net.Conn
	deadline := time.Now().Add(3 * time.Second)
	for ours == nil {
		PeersMutex.RLock()
		for _, oc := range outboundConns[SelfNonceTopic] {
			ours = oc
		}
		PeersMutex.RUnlock()
		if time.Now().After(deadline) {
			t.Fatal("the self-nonce stream was not registered")
		}
		time.Sleep(10 * time.Millisecond)
	}
	l.Close() // the re-dial will find nobody listening
	ours.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a failed re-dial did not end the lifecycle")
	}
	waitChanPeer(t, append(SelfNonceTopic[:], 127, 0, 0, 1), time.Second)
	if keys := selfNonceKeys(); len(keys) != 0 {
		t.Fatalf("a failed re-dial left the closed stream registered under %v", keys)
	}
	if !selfNonceLinkNeedsDial() {
		t.Fatal("the supervisor does not see the dead self-nonce link")
	}
}
