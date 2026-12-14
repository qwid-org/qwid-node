package tcpip

import (
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

// Stage 3B Task 2 (KEYS-07, design sections 1 "Deadlines" and 3): pending
// handshakes are counted per topic, 8 of each topic's 32 are reserved for
// operator-chosen sources and the node's own addresses, one IP holds at most
// 4 across all topics, and the responder waits for msg1 and msg3 under their
// own deadlines.

func foreignIP(i int) [4]byte { return [4]byte{198, 51, 100, byte(i)} }

// pendingSnapshot reads the slot counters under their lock.
func pendingSnapshot(topic [2]byte) (total, foreign, ips int) {
	pendingHandshakesMutex.Lock()
	defer pendingHandshakesMutex.Unlock()
	return pendingHandshakes[topic], pendingForeignHandshakes[topic], len(pendingHandshakesPerIP)
}

// requireNoPendingHandshakes: every counter is back to 0 and every table empty.
func requireNoPendingHandshakes(t *testing.T) {
	t.Helper()
	pendingHandshakesMutex.Lock()
	defer pendingHandshakesMutex.Unlock()
	if len(pendingHandshakes) != 0 || len(pendingForeignHandshakes) != 0 || len(pendingHandshakesPerIP) != 0 {
		t.Fatalf("slots leaked: per topic %v, foreign %v, per IP %v", pendingHandshakes, pendingForeignHandshakes, pendingHandshakesPerIP)
	}
}

func TestForeignSourcesCapPerTopic(t *testing.T) {
	requireNoPendingHandshakes(t)
	type res struct {
		topic      [2]byte
		ip         [4]byte
		privileged bool
	}
	var held []res
	reserve := func(topic [2]byte, ip [4]byte, privileged bool) bool {
		if tryReserveHandshake(topic, ip, privileged) {
			held = append(held, res{topic, ip, privileged})
			return true
		}
		return false
	}
	for i := 1; i <= 6; i++ {
		for k := 0; k < maxPendingHandshakesPerIP; k++ {
			if !reserve(NonceTopic, foreignIP(i), false) {
				t.Fatalf("foreign source %d, slot %d refused", i, k)
			}
		}
	}
	if total, foreign, _ := pendingSnapshot(NonceTopic); total != 24 || foreign != 24 {
		t.Fatalf("N holds %d (foreign %d), want 24", total, foreign)
	}
	if reserve(NonceTopic, foreignIP(7), false) {
		t.Fatal("a 25th foreign handshake on N was granted")
	}
	// Privileged sources (each at most 4 slots) fill N up to 32.
	granted := 0
	for i := 0; granted < 8; i++ {
		if !reserve(NonceTopic, [4]byte{203, 0, 113, byte(i / maxPendingHandshakesPerIP)}, true) {
			t.Fatalf("privileged reservation %d refused with N at %d", granted, 24+granted)
		}
		granted++
	}
	if total, _, _ := pendingSnapshot(NonceTopic); total != maxPendingHandshakesPerTopic {
		t.Fatalf("N holds %d, want %d", total, maxPendingHandshakesPerTopic)
	}
	if reserve(NonceTopic, [4]byte{203, 0, 113, 50}, true) {
		t.Fatal("a 33rd handshake on N was granted")
	}
	if !reserve(TransactionTopic, foreignIP(8), false) {
		t.Fatal("a full N refused a foreign handshake on T")
	}
	for _, r := range held {
		releaseHandshake(r.topic, r.ip, r.privileged)
	}
	requireNoPendingHandshakes(t)
}

func TestPerIPLimitAcrossTopics(t *testing.T) {
	requireNoPendingHandshakes(t)
	ip := foreignIP(20)
	steps := []struct {
		topic      [2]byte
		privileged bool
	}{{NonceTopic, false}, {NonceTopic, true}, {TransactionTopic, false}, {SyncTopic, true}}
	for i, s := range steps {
		if !tryReserveHandshake(s.topic, ip, s.privileged) {
			t.Fatalf("reservation %d refused", i)
		}
	}
	for _, topic := range [][2]byte{NonceTopic, TransactionTopic, SyncTopic, SelfNonceTopic} {
		for _, privileged := range []bool{false, true} {
			if tryReserveHandshake(topic, ip, privileged) {
				t.Fatalf("a 5th handshake of one IP granted on %s (privileged %v)", string(topic[:]), privileged)
			}
		}
	}
	for _, s := range steps {
		releaseHandshake(s.topic, ip, s.privileged)
	}
	requireNoPendingHandshakes(t)
}

// Review Focus 2: the node's own self-nonce link is never shut out by
// foreign sources on SS, nor by a full nonce topic.
func TestOwnSelfLinkGetsReservedSlot(t *testing.T) {
	requireNoPendingHandshakes(t)
	withTestMyIP(t, [4]byte{10, 0, 0, 7})
	var foreign [][4]byte
	for i := 1; len(foreign) < 24; i++ {
		ip := foreignIP(i / maxPendingHandshakesPerIP)
		if !tryReserveHandshake(SelfNonceTopic, ip, false) {
			t.Fatalf("foreign SS reservation %d refused", len(foreign))
		}
		foreign = append(foreign, ip)
	}
	var onN [][4]byte
	for i := 0; len(onN) < maxPendingHandshakesPerTopic; i++ {
		ip := [4]byte{203, 0, 113, byte(i / maxPendingHandshakesPerIP)}
		if !tryReserveHandshake(NonceTopic, ip, true) {
			t.Fatalf("N reservation %d refused", len(onN))
		}
		onN = append(onN, ip)
	}
	if !handshakeSourcePrivileged(SelfNonceTopic, MyIPSelfNonce) {
		t.Fatal("the node's own self-nonce address is not privileged")
	}
	if !tryReserveHandshake(SelfNonceTopic, MyIPSelfNonce, true) {
		t.Fatal("own self-nonce link refused behind 24 foreign handshakes on SS and a full N")
	}
	releaseHandshake(SelfNonceTopic, MyIPSelfNonce, true)
	for _, ip := range foreign {
		releaseHandshake(SelfNonceTopic, ip, false)
	}
	for _, ip := range onN {
		releaseHandshake(NonceTopic, ip, true)
	}
	requireNoPendingHandshakes(t)
}

// setHandshakePrivilegeForTest replaces the privilege rule Accept applies.
func setHandshakePrivilegeForTest(t *testing.T, f func([2]byte, [4]byte) bool) {
	t.Helper()
	handshakePrivilegeMu.Lock()
	saved := handshakePrivilegeOf
	handshakePrivilegeOf = f
	handshakePrivilegeMu.Unlock()
	t.Cleanup(func() {
		handshakePrivilegeMu.Lock()
		handshakePrivilegeOf = saved
		handshakePrivilegeMu.Unlock()
	})
}

// acceptVia dials l and runs Accept on it in the calling goroutine.
func acceptVia(t *testing.T, topic [2]byte, l *net.TCPListener) (net.Conn, error) {
	t.Helper()
	c, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	_, aerr := Accept(topic, l)
	return c, aerr
}

func TestOperatorPeerHandshakesBehind24Foreign(t *testing.T) {
	requireNoPendingHandshakes(t)
	withListenerWallet(t)
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	l, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	var foreign [][4]byte
	for i := 1; len(foreign) < 24; i++ {
		ip := foreignIP(i / maxPendingHandshakesPerIP)
		if !tryReserveHandshake(NonceTopic, ip, false) {
			t.Fatalf("foreign reservation %d refused", len(foreign))
		}
		foreign = append(foreign, ip)
	}

	// 127.0.0.1 is one of the node's own addresses: a reserved slot.
	c, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	done := make(chan error, 1)
	start := time.Now()
	go func() {
		_, _, hsErr := HandshakeInitiator(c, newTestIdentity(t), NonceTopic)
		done <- hsErr
	}()
	if _, err := Accept(NonceTopic, l); err != nil {
		t.Fatalf("privileged dial refused behind 24 foreign handshakes: %v", err)
	}
	select {
	case hsErr := <-done:
		if hsErr != nil {
			t.Fatalf("privileged handshake failed: %v", hsErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("privileged handshake did not complete within 2 s")
	}
	if el := time.Since(start); el > 2*time.Second {
		t.Fatalf("privileged handshake took %s", el)
	}

	// The same dial counted as foreign finds the 24 taken.
	setHandshakePrivilegeForTest(t, func([2]byte, [4]byte) bool { return false })
	_, aerr := acceptVia(t, NonceTopic, l)
	if aerr == nil || !strings.Contains(aerr.Error(), "too many handshakes in progress") {
		t.Fatalf("foreign dial behind 24 foreign handshakes: %v", aerr)
	}
	if IsIPBanned([4]byte{127, 0, 0, 1}) {
		t.Fatal("a refused slot banned its source")
	}
	for _, ip := range foreign {
		releaseHandshake(NonceTopic, ip, false)
	}
	waitNoPendingHandshakes(t)
}

// waitNoPendingHandshakes waits for the handshake goroutines Accept started.
func waitNoPendingHandshakes(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		pendingHandshakesMutex.Lock()
		n := len(pendingHandshakes) + len(pendingForeignHandshakes) + len(pendingHandshakesPerIP)
		pendingHandshakesMutex.Unlock()
		if n == 0 {
			return
		}
		if time.Now().After(deadline) {
			requireNoPendingHandshakes(t)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// tcpPair returns the two ends of a loopback TCP connection.
func tcpPair(t *testing.T) (server, client net.Conn) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	acc := make(chan net.Conn, 1)
	go func() {
		c, _ := l.Accept()
		acc <- c
	}()
	client, err = net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	server = <-acc
	if server == nil {
		t.Fatal("accept failed")
	}
	t.Cleanup(func() { server.Close(); client.Close() })
	return server, client
}

// helloFrom is a well-formed msg1 of id on topic.
func helloFrom(t *testing.T, id HandshakeIdentity, topic [2]byte) []byte {
	t.Helper()
	netTag, err := networkTag()
	if err != nil {
		t.Fatal(err)
	}
	nonce, err := randNonce()
	if err != nil {
		t.Fatal(err)
	}
	return encodeHello(topic, netTag, kemAlg, id.Scheme, id.PubKey, nonce, kemPubForTest(t))
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

type responderResult struct {
	err error
	at  time.Time
}

func runResponder(t *testing.T, server net.Conn) <-chan responderResult {
	t.Helper()
	self := newTestIdentity(t)
	out := make(chan responderResult, 1)
	go func() {
		_, _, err := HandshakeResponder(server, self, NonceTopic)
		out <- responderResult{err, time.Now()}
	}()
	return out
}

func waitResponder(t *testing.T, res <-chan responderResult) responderResult {
	t.Helper()
	select {
	case r := <-res:
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("responder did not return")
		return responderResult{}
	}
}

func TestResponderHelloDeadline(t *testing.T) {
	kemPubForTest(t) // skips without a KEM
	setHandshakeTimeoutsForTest(t, 200*time.Millisecond, 200*time.Millisecond, time.Second)
	server, _ := tcpPair(t)
	before := kemEncapsulations.Load()
	start := time.Now()
	r := waitResponder(t, runResponder(t, server))
	el := r.at.Sub(start)
	if !isTimeout(r.err) {
		t.Fatalf("silent client: %v, want a timeout", r.err)
	}
	if el < 150*time.Millisecond || el > 500*time.Millisecond {
		t.Fatalf("silent client released after %s, want ~200 ms", el)
	}
	if handshakePenalised(r.err) {
		t.Fatal("a hello timeout charges the peer")
	}
	if kemEncapsulations.Load() != before {
		t.Fatal("a silent client cost a KEM encapsulation")
	}
}

func TestResponderFinishDeadline(t *testing.T) {
	kemPubForTest(t)
	setHandshakeTimeoutsForTest(t, 200*time.Millisecond, 200*time.Millisecond, time.Second)
	server, client := tcpPair(t)
	res := runResponder(t, server)
	if err := writeFrame(client, helloFrom(t, newTestIdentity(t), NonceTopic)); err != nil {
		t.Fatal(err)
	}
	if _, err := readFrame(client, maxHandshakeFrame); err != nil {
		t.Fatalf("msg2: %v", err)
	}
	got := time.Now()
	r := waitResponder(t, res) // no msg3
	if !isTimeout(r.err) {
		t.Fatalf("missing msg3: %v, want a timeout", r.err)
	}
	if el := r.at.Sub(got); el > 500*time.Millisecond {
		t.Fatalf("missing msg3 released %s after msg2, want ~200 ms", el)
	}
	if handshakePenalised(r.err) {
		t.Fatal("a finish timeout charges the peer")
	}
}

func TestResponderTotalDeadline(t *testing.T) {
	kemPubForTest(t)
	setHandshakeTimeoutsForTest(t, time.Second, time.Second, 300*time.Millisecond)
	server, client := tcpPair(t)
	hello := helloFrom(t, newTestIdentity(t), NonceTopic)
	start := time.Now()
	res := runResponder(t, server)
	time.Sleep(150 * time.Millisecond)
	if err := writeFrame(client, hello); err != nil {
		t.Fatal(err)
	}
	_, _ = readFrame(client, maxHandshakeFrame) // msg2, or a closed connection
	r := waitResponder(t, res)
	if r.err == nil {
		t.Fatal("handshake without msg3 succeeded")
	}
	if el := r.at.Sub(start); el > 650*time.Millisecond {
		t.Fatalf("whole exchange released after %s, want ~300 ms", el)
	}
	if handshakePenalised(r.err) {
		t.Fatal("a total timeout charges the peer")
	}
}

// Every exit of the accept path returns its slot: success, a refusal, a
// charged refusal, a timeout and a panic.
func TestHandshakeSlotReleasedOnEveryExit(t *testing.T) {
	requireNoPendingHandshakes(t)
	withListenerWallet(t)
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	fakeBanClock(t, 1_000_000)
	kemPubForTest(t)
	setHandshakeTimeoutsForTest(t, 200*time.Millisecond, 200*time.Millisecond, time.Second)
	src := foreignIP(99)

	run := func(name string, client func(c net.Conn)) {
		t.Helper()
		server, c := tcpPair(t)
		if !tryReserveHandshake(NonceTopic, src, false) {
			t.Fatalf("%s: slot refused", name)
		}
		go client(c)
		func() {
			defer func() { _ = recover() }()
			runInboundHandshake(NonceTopic, server.(*net.TCPConn), src, false)
		}()
		requireNoPendingHandshakes(t)
	}

	run("success", func(c net.Conn) { _, _, _ = HandshakeInitiator(c, newTestIdentity(t), NonceTopic) })
	run("another version", func(c net.Conn) { _ = writeFrame(c, []byte{0, 0, 3, 0x81, 1}) })
	run("another network", func(c net.Conn) {
		h := helloFrom(t, newTestIdentity(t), NonceTopic)
		h[7] ^= 0xFF
		_ = writeFrame(c, h)
	})
	run("peer went away", func(c net.Conn) { c.Close() })
	run("hello timeout", func(c net.Conn) {})
	run("finish timeout", func(c net.Conn) {
		_ = writeFrame(c, helloFrom(t, newTestIdentity(t), NonceTopic))
		_, _ = readFrame(c, maxHandshakeFrame)
	})
	run("oversized frame (charged)", func(c net.Conn) { _, _ = c.Write([]byte{0x7F, 0, 0, 0}) })

	saved := localHandshakeIdentity
	t.Cleanup(func() { localHandshakeIdentity = saved })
	localHandshakeIdentity = func() (HandshakeIdentity, error) { panic("test panic in the handshake") }
	run("panic", func(c net.Conn) {})
}

// The refusal log is keyed on (IP, refusal class): a first EOF line does
// not hide that IP's later version or network WARNING, and a charged
// refusal is always logged.
func TestHandshakeRefusalLogPerClass(t *testing.T) {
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
	ip := [4]byte{203, 0, 113, 7}
	wrap := func(e error) error { return fmt.Errorf("handshake: %w", e) }
	steps := []struct {
		err  error
		want bool
	}{
		{io.EOF, true},
		{io.EOF, false},
		{wrap(ErrHandshakeVersion), true},
		{wrap(ErrHandshakeVersion), false},
		{wrap(ErrHandshakeNetwork), true},
		{wrap(ErrHandshakeNetwork), false},
		{wrap(ErrHandshakeSignature), true},
		{wrap(ErrHandshakeSignature), true},
		{wrap(ErrHandshakeFrameTooLarge), true},
		{wrap(ErrHandshakeFrameTooLarge), true},
	}
	for i, s := range steps {
		if got := logHandshakeRefusal(ip, s.err); got != s.want {
			t.Fatalf("step %d (%v): logged %v, want %v", i, s.err, got, s.want)
		}
	}
	if logHandshakeRefusal([4]byte{203, 0, 113, 8}, io.EOF) != true {
		t.Fatal("another IP's EOF hidden")
	}
}

// setHandshakeTimeoutsForTest shortens the handshake deadlines for one test.
func setHandshakeTimeoutsForTest(t *testing.T, hello, finish, total time.Duration) {
	t.Helper()
	handshakeTimeoutsMu.Lock()
	h, f, a := handshakeHelloTimeout, handshakeFinishTimeout, handshakeTimeout
	handshakeHelloTimeout, handshakeFinishTimeout, handshakeTimeout = hello, finish, total
	handshakeTimeoutsMu.Unlock()
	t.Cleanup(func() {
		handshakeTimeoutsMu.Lock()
		handshakeHelloTimeout, handshakeFinishTimeout, handshakeTimeout = h, f, a
		handshakeTimeoutsMu.Unlock()
	})
}

// The deadlines hold the design's values.
func TestHandshakeDeadlineValues(t *testing.T) {
	hello, finish, total := currentHandshakeTimeouts()
	if hello != 5*time.Second || finish != 5*time.Second || total != 10*time.Second {
		t.Fatalf("deadlines %v/%v/%v, want 5s/5s/10s", hello, finish, total)
	}
	if maxPendingHandshakesPerTopic != 32 || reservedHandshakeSlots != 8 || maxPendingHandshakesPerIP != 4 {
		t.Fatal("slot values differ from the design (32 per topic, 8 reserved, 4 per IP)")
	}
}

// whitelistForTest whitelists ip for one test.
func whitelistForTest(t *testing.T, ip [4]byte) {
	t.Helper()
	bannedIPMutex.Lock()
	was := whiteListIPs[ip]
	whiteListIPs[ip] = true
	bannedIPMutex.Unlock()
	t.Cleanup(func() {
		bannedIPMutex.Lock()
		if !was {
			delete(whiteListIPs, ip)
		}
		bannedIPMutex.Unlock()
	})
}

// operatorPeerForTest adds ip as a CLI peer for one test.
func operatorPeerForTest(t *testing.T, ip [4]byte) {
	t.Helper()
	operatorPeersMutex.RLock()
	was := operatorPeers[ip]
	operatorPeersMutex.RUnlock()
	AddOperatorPeer(ip)
	t.Cleanup(func() {
		if !was {
			operatorPeersMutex.Lock()
			delete(operatorPeers, ip)
			operatorPeersMutex.Unlock()
		}
	})
}

// Ruling R15: the production privilege rule, branch by branch, with
// documentation addresses. A peer we merely hold an outbound connection to
// (one peer discovery can make us dial) is NOT privileged for slots,
// although IsOperatorChosenSource names it.
func TestHandshakePrivilegeRule(t *testing.T) {
	isolateConnMaps(t)
	withTestMyIP(t, [4]byte{10, 0, 0, 7})
	white, cli, plain, dialled := [4]byte{203, 0, 113, 21}, [4]byte{203, 0, 113, 22}, [4]byte{198, 51, 100, 23}, [4]byte{198, 51, 100, 24}
	whitelistForTest(t, white)
	operatorPeerForTest(t, cli)
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()
	register(outboundConns, SyncTopic, dialled, c1)
	if !IsOperatorChosenSource(SyncTopic, dialled) {
		t.Fatal("setup: the dialled peer is not an outbound-connection peer")
	}
	for _, c := range []struct {
		name string
		ip   [4]byte
		want bool
	}{
		{"whitelisted", white, true},
		{"CLI peer", cli, true},
		{"own self-nonce address", MyIPSelfNonce, true},
		{"plain foreign", plain, false},
		{"outbound sync connection only", dialled, false},
	} {
		for _, topic := range [][2]byte{SyncTopic, NonceTopic, SelfNonceTopic} {
			if got := handshakeSourcePrivileged(topic, c.ip); got != c.want {
				t.Fatalf("%s on %s: privileged %v, want %v", c.name, string(topic[:]), got, c.want)
			}
		}
	}
}

// A charged refusal of a source that is never banned (whitelisted) goes
// through the (IP, class) limiter; a banned source always logs.
func TestChargedRefusalOfWhitelistedSourceIsLimited(t *testing.T) {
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
	white, other := [4]byte{203, 0, 113, 31}, [4]byte{203, 0, 113, 32}
	whitelistForTest(t, white)
	big := fmt.Errorf("handshake: %w", ErrHandshakeFrameTooLarge)
	sig := fmt.Errorf("handshake: %w", ErrHandshakeSignature)
	if !logHandshakeRefusal(white, big) || logHandshakeRefusal(white, big) {
		t.Fatal("a whitelisted source's oversized frames: want one line per interval")
	}
	if !logHandshakeRefusal(white, sig) || logHandshakeRefusal(white, sig) {
		t.Fatal("a whitelisted source's bad signatures: want one line per interval (own class)")
	}
	for i := 0; i < 3; i++ {
		if !logHandshakeRefusal(other, big) {
			t.Fatal("a banned source's charged refusal not logged")
		}
	}
	now = now.Add(handshakeRefusalLogInterval + time.Second)
	if !logHandshakeRefusal(white, big) {
		t.Fatal("a whitelisted source not logged again after the interval")
	}
}
