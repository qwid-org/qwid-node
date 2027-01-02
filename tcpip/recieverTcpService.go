package tcpip

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"golang.org/x/exp/rand"
)

var (
	peersConnected      = map[[6]byte][2]byte{}
	validPeersConnected = map[[4]byte]int{}
	nodePeersConnected  = map[[4]byte]int{}
	oldPeers            = map[[6]byte][2]byte{}
	PeersCount          = 0
	waitChan            = make(chan []byte)
	tcpConnections      = make(map[[2]byte]map[[4]byte]net.Conn)
	// acceptedConnections identifies entries installed by the listener.  An
	// outbound connection may temporarily occupy tcpConnections until the peer's
	// matching inbound stream arrives; replacing that entry must not close the
	// outbound stream because its receive loop is still using it.
	acceptedConnections = make(map[[2]byte]map[[4]byte]net.Conn)
	// outboundConns tracks the connection each outbound receive loop is
	// currently reading from, keyed like tcpConnections. It is NOT a send path —
	// when an accepted connection already occupies tcpConnections the outbound
	// stream lives only here. RecycleTopicConnection must be able to close it:
	// otherwise the receive loop never notices the recycle, keeps holding the
	// dialing-dedup slot, and every fresh dial dies with "connection already
	// active or pending" while the topic has no send path at all.
	outboundConns    = make(map[[2]byte]map[[4]byte]net.Conn)
	PeersMutex       = &sync.RWMutex{}
	Quit             <-chan struct{}
	TransactionTopic = [2]byte{'T', 'T'}
	NonceTopic       = [2]byte{'N', 'N'}
	SelfNonceTopic   = [2]byte{'S', 'S'}
	SyncTopic        = [2]byte{'B', 'B'}
	RPCTopic         = [2]byte{'R', 'P'}
)

var Ports = map[[2]byte]int{
	TransactionTopic: 19023,
	NonceTopic:       18023,
	SelfNonceTopic:   17023,
	SyncTopic:        16023,
	RPCTopic:         19009,
}

// portsMutex orders this package's reads of Ports against a test that
// points a topic at its own listener (setPortForTest): a listener or dial
// goroutine of an earlier test may still read it. Nothing in a node writes
// Ports.
var portsMutex sync.RWMutex

// portOf is Ports[topic].
func portOf(topic [2]byte) int {
	portsMutex.RLock()
	defer portsMutex.RUnlock()
	return Ports[topic]
}

var MyIP [4]byte

// Last inbound activity per (topic, ip), at second granularity. The receive
// loops track bytes-arrived locally for their own quiet-connection timeout;
// this shared view exists for the missing-transaction watchdog, which must not
// recycle a link that is mid-way through delivering a large answer. A
// completed message is the only thing that layer can see on its own, and a
// multi-MB batch over a slow uplink takes longer to complete than its silence
// threshold - so without this it tore down exactly the transfers it was
// waiting for.
var (
	lastInboundMutex sync.Mutex
	lastInbound      = map[[6]byte]time.Time{}
)

// NoteInbound records that bytes arrived on (topic, ip). Called from the
// receive loops; cheap enough per fragment, but callers throttle to ~1/s.
func NoteInbound(topic [2]byte, ip [4]byte) {
	var k [6]byte
	copy(k[:2], topic[:])
	copy(k[2:], ip[:])
	lastInboundMutex.Lock()
	// Bound the map: connections come and go with peer churn, and nothing else
	// deletes entries. 64 is far above topics x live peers.
	if len(lastInbound) > 64 {
		cut := time.Now().Add(-10 * time.Minute)
		for a, t := range lastInbound {
			if t.Before(cut) {
				delete(lastInbound, a)
			}
		}
	}
	lastInbound[k] = time.Now()
	lastInboundMutex.Unlock()
}

// SinceLastInbound reports how long ago bytes last arrived on (topic, ip);
// ok is false when nothing was ever recorded.
func SinceLastInbound(topic [2]byte, ip [4]byte) (time.Duration, bool) {
	var k [6]byte
	copy(k[:2], topic[:])
	copy(k[2:], ip[:])
	lastInboundMutex.Lock()
	t, ok := lastInbound[k]
	lastInboundMutex.Unlock()
	if !ok {
		return 0, false
	}
	return time.Since(t), true
}

// MyIPSelfNonce is the address the node dials ITSELF at on the self-nonce
// topic: always 127.0.0.1 (selfNonceAddress).
var MyIPSelfNonce [4]byte

// selfNonceLoopback: the self-nonce link never leaves the host.
var selfNonceLoopback = [4]byte{127, 0, 0, 1}

// selfNonceAddress is the address of the self-nonce link, given the
// NODE_IP_SELF_NONCE setting: 127.0.0.1 whatever it says. The link carries
// this node's own nonces and blocks back to it; dialled at the public address
// (the default before) it needed hairpin NAT, failed behind CGNAT, and put
// port 17023 on the network for nothing. The setting is accepted and
// ignored, with one line when it names another address.
func selfNonceAddress(env string) [4]byte {
	if env != "" && env != "127.0.0.1" {
		logger.GetLogger().Printf("NODE_IP_SELF_NONCE=%s is ignored: the self-nonce link always uses 127.0.0.1", env)
	}
	return selfNonceLoopback
}

// listenIPOf is the address topic's listener binds: 127.0.0.1 for the
// self-nonce topic, every interface for the others.
func listenIPOf(topic [2]byte) [4]byte {
	if topic == SelfNonceTopic {
		return selfNonceLoopback
	}
	return [4]byte{}
}

var InternalIP [4]byte

func init() {
	// All services and the main loop must observe the same termination signal.
	shutdown, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	Quit = shutdown.Done()
	go func() {
		<-Quit
		stop()
	}()
	MyIP = GetIp()
	copy(InternalIP[:], MyIP[:])
	MyIPSelfNonce = selfNonceAddress(os.Getenv("NODE_IP_SELF_NONCE"))

	logger.GetLogger().Println("Discover MyIP: ", MyIP)
	for k := range Ports {
		tcpConnections[k] = map[[4]byte]net.Conn{}
		acceptedConnections[k] = map[[4]byte]net.Conn{}
	}
	// Get NODE_IP environment variable
	ips := os.Getenv("NODE_IP")
	if ips == "" {
		logger.GetLogger().Println("Warning: NODE_IP environment variable is not set")
		return
	}

	// Parse the IP address
	ip := net.ParseIP(ips)
	if ip == nil {
		logger.GetLogger().Fatalf("Failed to parse NODE_IP '%s' as an IP address", ips)
	}

	ip4 := ip.To4()
	if ip4 == nil {
		logger.GetLogger().Fatalf("Failed to parse NODE_IP '%s' as 4 byte format", ips)
	}
	// Assign the parsed IP to tcpip.MyIP
	MyIP = [4]byte(ip4)

	AddWhiteListIPs(MyIP)
	AddWhiteListIPs(MyIPSelfNonce)
	AddWhiteListIPs([4]byte{0, 0, 0, 0})
	// Rest of your application logic here...
	logger.GetLogger().Printf("Successfully set NODE_IP to %d.%d.%d.%d", int(MyIP[0]), int(MyIP[1]), int(MyIP[2]), int(MyIP[3]))
	validPeersConnected[MyIP] = 100
	validPeersConnected[MyIPSelfNonce] = 100
	AllowPrivatePeers = os.Getenv("ALLOW_PRIVATE_PEERS") == "true"
	// Get BLACKLIST_IP environment variable (comma-separated, permanent bans)
	ips = os.Getenv("BLACKLIST_IP")
	if ips != "" {
		for _, ipStr := range strings.Split(ips, ",") {
			ipStr = strings.TrimSpace(ipStr)
			ip = net.ParseIP(ipStr)
			if ip == nil {
				logger.GetLogger().Printf("Warning: Failed to parse BLACKLIST_IP '%s' as an IP address\n", ipStr)
				continue
			}
			ip4 = ip.To4()
			if ip4 == nil {
				logger.GetLogger().Printf("Warning: failed to parse BLACKLIST_IP '%s' as 4 byte format\n", ipStr)
				continue
			}
			logger.GetLogger().Printf("Permanently blacklisting IP %s", ipStr)
			AddBlackListIPs([4]byte(ip4))
		}
	}
	// Get WHITELIST_IP environment variable
	ips = os.Getenv("WHITELIST_IP")
	if ips == "" {
		logger.GetLogger().Println("Warning: WHITELIST_IP environment variable is not set")
		return
	}

	// Split the string into individual IP addresses
	ipStrings := strings.Split(ips, ",")
	// Process each IP address
	for _, ipStr := range ipStrings {
		logger.GetLogger().Println(ipStr)
		// Trim any whitespace
		ipStr = strings.TrimSpace(ipStr)

		// Parse the IP address
		ip = net.ParseIP(ipStr)
		if ip == nil {
			logger.GetLogger().Printf("Warning: Failed to parse WHITELIST_IP '%s' as an IP address\n", ipStr)
			return
		}

		ip4 = ip.To4()
		if ip4 == nil {
			logger.GetLogger().Printf("Warning: failed to parse WHITELIST_IP '%s' as 4 byte format\n", ipStr)
			return
		}
		AddWhiteListIPs([4]byte(ip4))
	}
}

func GetIp() [4]byte {
	ifaces, err := net.Interfaces()
	if err != nil {
		logger.GetLogger().Println("Can not obtain net interface")
		return [4]byte{}
	}
	ipInternal := [4]byte{}
	zeros := [4]byte{}
	for _, i := range ifaces {
		addrs, err := i.Addrs()
		if err != nil {
			logger.GetLogger().Println("Can not get net addresses")
			return [4]byte{}
		}
		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			ip4 := ip.To4()
			if ip4 == nil {
				continue
			}
			if ip.IsLoopback() {
				continue
			}
			if !ip.IsPrivate() {
				return [4]byte(ip.To4())
			} else if bytes.Equal(ipInternal[:], zeros[:]) {
				ipInternal = [4]byte(ip.To4())
			}
		}
	}
	return ipInternal
}
func Listen(ip [4]byte, port int) (*net.TCPListener, error) {
	ipport := fmt.Sprintf("%d.%d.%d.%d:%d", ip[0], ip[1], ip[2], ip[3], port)
	protocol := "tcp"
	addr, err := net.ResolveTCPAddr(protocol, ipport)
	if err != nil {
		logger.GetLogger().Println("Wrong Address", err)
		return nil, err
	}
	conn, err := net.ListenTCP(protocol, addr)
	if err != nil {
		logger.GetLogger().Printf("Some error %v\n", err)
		return nil, err
	}
	return conn, nil
}

func Accept(topic [2]byte, conn *net.TCPListener) (*net.TCPConn, error) {
	tcpConn, err := conn.AcceptTCP()
	if err != nil {
		return nil, fmt.Errorf("error accepting connection: %w", err)
	}

	ip, err := parsePeerIP(tcpConn)
	if err != nil {
		tcpConn.Close()
		return nil, fmt.Errorf("registration failed for connection: %w", err)
	}
	if !admitInbound(topic, ip) {
		tcpConn.Close()
		return nil, fmt.Errorf("registration failed for connection")
	}
	// NP-H2: bound concurrent inbound connections per topic. Whitelisted operators bypass.
	if !isWhitelisted(ip) && inboundCapReached(topic) {
		tcpConn.Close()
		return nil, fmt.Errorf("inbound connection cap reached for topic")
	}
	// S1-04: and per source. Each handshake key gets its own handle, and keys
	// are free, so without this one machine could take every slot.
	if !isWhitelisted(ip) && inboundPerSourceCapReached(topic, ip) {
		tcpConn.Close()
		return nil, fmt.Errorf("inbound connection cap reached for source %v", ip)
	}

	// S1-02: the handshake runs off the accept loop. Done inline, one peer
	// that connects and stays silent held the listener for the whole
	// handshake timeout, so a handful of such connections a minute kept every
	// honest peer out. In-flight handshakes are bounded per topic and per
	// source instead (KEYS-07). The privilege is decided here, BEFORE the
	// slot lock.
	privileged := handshakeSourcePrivileged(topic, ip)
	if !tryReserveHandshake(topic, ip, privileged) {
		tcpConn.Close()
		return nil, fmt.Errorf("too many handshakes in progress")
	}
	go runInboundHandshake(topic, tcpConn, ip, privileged)
	return tcpConn, nil
}

// runInboundHandshake completes an accepted connection's handshake and
// returns the slot Accept reserved for it on every exit - success, each
// refusal, a timeout or a panic (the deferred release runs while a panic
// unwinds). A leaked slot would end in a node that accepts nobody.
func runInboundHandshake(topic [2]byte, tcpConn *net.TCPConn, ip [4]byte, privileged bool) {
	defer releaseHandshake(topic, ip, privileged)
	// completeInboundHandshake logs its own failures: a handshake refusal
	// through the per-source limiter (logHandshakeRefusal), so a peer on
	// another version redialling every few seconds does not flood the log.
	_ = completeInboundHandshake(topic, tcpConn, ip)
}

// completeInboundHandshake authenticates an accepted connection, wraps it in
// the encrypted record layer and publishes it. It closes tcpConn on failure.
func completeInboundHandshake(topic [2]byte, tcpConn *net.TCPConn, ip [4]byte) error {
	// NP-C3: run the peer-auth handshake on the freshly accepted connection
	// BEFORE it is published into tcpConnections. tcpConn is owned by this
	// goroutine alone and is not reachable by any other (LoopSend, the receive
	// loop in StartNewConnection, etc.) until publishAcceptedConn below runs —
	// so there is no reader/writer racing the handshake frames on this stream.
	self, idErr := localHandshakeIdentity()
	if idErr != nil {
		logger.GetLogger().Println("handshake: cannot build identity:", idErr)
		tcpConn.Close()
		return fmt.Errorf("handshake identity unavailable")
	}
	// TCP options go on the raw *net.TCPConn before the handshake and before
	// it is wrapped in encryptedConn (net.Conn has no SetKeepAlive).
	//
	// The keepalive PERIOD matters as much as the flag: without it the OS
	// default applies (2 hours on Linux), so when the remote peer restarted,
	// this accepted socket stayed "alive" for hours while every write to it -
	// bx answers above all - vanished into the kernel buffer with no error.
	// The peer meanwhile starved on missing transactions with no clue why.
	// 30s matches what the outbound dial path sets. The send buffer cap
	// (stage 3B) is set here too, except on the self-nonce link.
	tuneTCPConn(tcpConn, topic)
	peerID, sKeys, hsErr := HandshakeResponder(tcpConn, self, topic)
	if hsErr != nil {
		tcpConn.Close()
		logHandshakeRefusal(ip, hsErr)
		// Stage 3B: only a signature that fails under the presented key and
		// an oversized frame charge the peer (typed, handshakePenalised).
		// Another version, topic, network or KEM, a self-presentation, a
		// malformed field or a transport failure charge nobody: the peer
		// may be an honest node on another release or network, or may
		// simply have restarted.
		if handshakePenalised(hsErr) {
			BanIP(ip)
		}
		return fmt.Errorf("inbound handshake failed: %w", hsErr)
	}
	logPeerAuthenticated(topic, ip, peerID)
	// NETWORK-04: the self-nonce topic carries our own nonces back to us, so
	// its peer must be this node - recognised by the node id the handshake
	// authenticated, never by address (behind a hairpin NAT our own link
	// arrives from the router's address, and another node behind the same
	// NAT shares ours). Another node is refused: closed, not published, not
	// banned (an honest old binary may dial it).
	// Since stage 3B the handshake refuses such a peer itself
	// (ErrHandshakeNotSelf); this check stays as defence in depth.
	if topic == SelfNonceTopic && !bytes.Equal(peerID.GetBytes(), self.Address.GetBytes()) {
		tcpConn.Close()
		err := fmt.Errorf("self-nonce connection from another node %x refused", peerID.GetBytes())
		logger.GetLogger().Println(err)
		return err
	}

	// Task 3: wrap the raw, now-authenticated stream in the AEAD record layer
	// using the keys the handshake just derived. Use sKeys directly — routing
	// it through a shared (topic, ip)-keyed map would collide with the
	// concurrent initiator handshake on a self-connection (genesis node dialing
	// itself on 127.0.0.1), clobbering the directional keys and breaking
	// decryption on both ends.
	if sKeys == nil {
		logger.GetLogger().Println("inbound handshake: no session keys derived for", ip)
		tcpConn.Close()
		return fmt.Errorf("inbound handshake: session keys unavailable")
	}
	ec, err := newEncryptedConn(tcpConn, sKeys)
	if err != nil {
		logger.GetLogger().Println("inbound handshake: failed to wrap connection:", err)
		tcpConn.Close()
		return fmt.Errorf("inbound handshake: encryptedConn wrap failed: %w", err)
	}

	// Key the connection by the authenticated peer's HANDLE, not the transport
	// IP: two nodes behind one NAT arrive from the same IP and used to evict
	// each other's accepted stream on the shared (topic, ip) slot. The handle
	// keeps them apart everywhere downstream (maps, claims, counters). Our own
	// self-connection keeps the transport key (see connKeyFor).
	key := connKeyFor(peerID, ip)
	if !publishAcceptedConn(topic, key, peerID, ec) {
		return fmt.Errorf("inbound connection from %v not kept: its peer handle was evicted, or the topic filled up, during the handshake", ip)
	}
	// Read the inbound stream too. A peer that cannot be dialed back (NAT)
	// sends on the very link it dialed to us; without a reader here it was
	// mute. Self-connections keep the historical single-reader model (the dial
	// end reads), so no reader is spawned for them (key == transport IP then).
	if IsPeerHandle(key) {
		go acceptedReceiveLoop(topic, key, ip, peerID, ec)
	}
	return nil
}

// Bounds on inbound handshakes in flight (S1-02, KEYS-07; design section
// 3). A handshake costs a KEM encapsulation and a signature and may wait up
// to handshakeTimeout, so in-flight handshakes are capped:
//   - per topic, maxPendingHandshakesPerTopic (each topic its own, the
//     self-nonce topic included, so the node's own link never competes with
//     the other topics);
//   - of those, reservedHandshakeSlots are left to privileged sources
//     (handshakeSourcePrivileged: WHITELIST_IP, CLI peers and the node's own
//     addresses; ruling R15) - other sources hold at most
//     maxPendingHandshakesPerTopic - reservedHandshakeSlots per topic;
//   - per source IP, maxPendingHandshakesPerIP across ALL topics.
//
// Nothing is exempt from the count. A refusal closes the connection and
// charges nobody. The tables are bounded: pendingHandshakes and
// pendingForeignHandshakes have one entry per listener topic, and
// pendingHandshakesPerIP at most (number of topics x
// maxPendingHandshakesPerTopic) entries, since each entry holds a slot;
// every entry is deleted when it reaches 0.
const (
	maxPendingHandshakesPerTopic = 32
	reservedHandshakeSlots       = 8
	maxPendingHandshakesPerIP    = 4
)

var (
	pendingHandshakesMutex   sync.Mutex
	pendingHandshakes        = map[[2]byte]int{} // per topic, every source
	pendingForeignHandshakes = map[[2]byte]int{} // per topic, unprivileged sources
	pendingHandshakesPerIP   = map[[4]byte]int{} // per source IP, all topics
)

// handshakePrivilegeOf decides whether a source may use a topic's reserved
// slots; tests replace it (handshakePrivilegeMu guards the variable, not
// the call).
var (
	handshakePrivilegeMu sync.RWMutex
	handshakePrivilegeOf = defaultHandshakePrivilege
)

// defaultHandshakePrivilege (ruling R15): a source the operator configured
// (isConfiguredSource: WHITELIST_IP, a CLI peer) or one of the node's own
// addresses (loopback, MyIP, MyIPSelfNonce). NOT a peer we merely hold an
// outbound connection to, which IsOperatorChosenSource also names: peer
// discovery dials addresses a remote party advertises, so such a party
// could make itself privileged and fill a topic's reserved slots. topic is
// not consulted.
func defaultHandshakePrivilege(_ [2]byte, ip [4]byte) bool {
	return IsConfiguredSource(ip)
}

// handshakeSourcePrivileged reports whether ip may take topic's reserved
// handshake slots. It takes bannedIPMutex and operatorPeersMutex (read):
// call it before pendingHandshakesMutex, never under it.
func handshakeSourcePrivileged(topic [2]byte, ip [4]byte) bool {
	handshakePrivilegeMu.RLock()
	f := handshakePrivilegeOf
	handshakePrivilegeMu.RUnlock()
	return f(topic, ip)
}

// tryReserveHandshake takes a pending-handshake slot on topic for ip, or
// reports false: topic full, the unreserved share full for an unprivileged
// source, or ip at its limit across all topics. A true answer must be
// matched by exactly one releaseHandshake with the same arguments.
func tryReserveHandshake(topic [2]byte, ip [4]byte, privileged bool) bool {
	pendingHandshakesMutex.Lock()
	defer pendingHandshakesMutex.Unlock()
	if pendingHandshakes[topic] >= maxPendingHandshakesPerTopic ||
		(!privileged && pendingForeignHandshakes[topic] >= maxPendingHandshakesPerTopic-reservedHandshakeSlots) ||
		pendingHandshakesPerIP[ip] >= maxPendingHandshakesPerIP {
		return false
	}
	pendingHandshakes[topic]++
	if !privileged {
		pendingForeignHandshakes[topic]++
	}
	pendingHandshakesPerIP[ip]++
	return true
}

// releaseHandshake returns a slot tryReserveHandshake granted.
func releaseHandshake(topic [2]byte, ip [4]byte, privileged bool) {
	pendingHandshakesMutex.Lock()
	defer pendingHandshakesMutex.Unlock()
	decrementOrDelete(pendingHandshakes, topic)
	if !privileged {
		decrementOrDelete(pendingForeignHandshakes, topic)
	}
	decrementOrDelete(pendingHandshakesPerIP, ip)
}

func decrementOrDelete[K comparable](m map[K]int, k K) {
	if m[k]--; m[k] <= 0 {
		delete(m, k)
	}
}

// Send writes one message to conn now, framed. Outbound topic traffic goes
// through LoopSend and the per-connection queues instead (sender.go); this is
// the direct write for a caller that owns conn's writes.
func Send(conn net.Conn, message []byte) error {
	return writeEncodedFrame(conn, encodeFrame(message))
}

// writeEncodedFrame writes an already encoded frame to conn under the size-based
// write deadline. Only the connection's sender (or the owner of a connection
// not yet published) calls it: two writers on one connection would
// interleave frames and break the encrypted transport's record counter.
func writeEncodedFrame(conn net.Conn, message []byte) error {
	// The write deadline scales with the message. A flat deadline broke the
	// connection in a way no retry could fix: the encrypted transport writes
	// AEAD records under a running counter, so a timeout that lands mid-record
	// leaves half a record on the wire while the counter has already moved on.
	// From that moment every record the peer reads fails to decrypt - the
	// "error in read. Closing connection" storm - and only a fresh dial and
	// handshake can resynchronise.
	//
	// 64KB/s (not p2p's 256KB/s): the slowest link this network actually runs
	// over is mobile with ~50KB/s of usable uplink, where a 3MB batch takes a
	// minute. A deadline sized for 256KB/s would cut that transfer off at ~16s
	// every time - the exact failure this exists to prevent, now guaranteed on
	// the link most prone to it. Small messages keep the old snappy deadline.
	//
	// This deadline is the OVERALL bound. Below it every socket write slice
	// must complete within writeStallTimeout (stallConn, sender.go): the
	// encrypted connection carries a stallConn under its records; a plain
	// connection is wrapped here for the write.
	// The frame must also keep the average rate that finishes it by that
	// deadline (frameMinRate, R3-NETWORK-05), so a trickling reader gives its
	// cap of the topic budget back about writeRateGrace in.
	sc, sliced := conn.(*stallConn)
	if ec, encrypted := conn.(*encryptedConn); encrypted {
		sc, sliced = ec.raw.(*stallConn)
	} else if !sliced {
		sc, sliced = &stallConn{Conn: conn}, true
		conn = sc
	}
	if sliced {
		sc.beginFrame(len(message))
	} else {
		conn.SetWriteDeadline(time.Now().Add(frameWriteDeadline(len(message))))
	}

	_, err := conn.Write(message)
	if err != nil {
		logger.GetLogger().Printf("Can't send response: %v", err)
		return err
	}
	return nil
}

// Receive reads data from the connection with a 30 s read deadline. conn is
// an encryptedConn for every authenticated peer; Read decrypts. The answer
// is the bytes read, nil for a timeout (no data yet), "<-CLS->" for a closed
// stream, "<-BAD->" for a record that failed authentication or declared an
// invalid length (ErrRecordCorrupt: the connection is broken for good, every
// later read answers the same) and "<-ERR->" for any other read error. Each
// caller decides what to do: the outbound loop ends its lifecycle on
// "<-BAD->" and re-dials through discovery, and retries in place on
// "<-ERR->" (ConnectionMaxTries, then an in-loop re-dial).
func Receive(topic [2]byte, conn net.Conn) []byte {
	return receiveWithin(conn, 30*time.Second)
}

// receiveWithin is Receive with a read deadline of wait from now.
func receiveWithin(conn net.Conn, wait time.Duration) []byte {
	if conn == nil {
		return []byte("<-CLS->")
	}

	conn.SetReadDeadline(time.Now().Add(wait))
	// S1-03: read into a pooled buffer and return only the bytes received. A
	// fresh 64KB buffer per read let a peer sending tiny records force ~3000x
	// more allocation than it sent.
	bufp := receiveBufferPool.Get().(*[]byte)
	defer receiveBufferPool.Put(bufp)
	buf := *bufp
	n, err := conn.Read(buf)

	if err != nil {
		if err == io.EOF {
			return []byte("<-CLS->")
		}
		if errors.Is(err, ErrRecordCorrupt) {
			return []byte("<-BAD->")
		}
		if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
			return nil // read timeout, not an error — just no data yet
		}
		//handleConnectionError(err, topic, conn)
		return []byte("<-ERR->")
	}

	return append([]byte(nil), buf[:n]...)
}

// receiveBufSize: 64KB reads, because a full-block sync answer runs to
// megabytes and 1KB reads meant thousands of syscall+decrypt round trips per
// message.
const receiveBufSize = 65536

var receiveBufferPool = sync.Pool{New: func() any {
	b := make([]byte, receiveBufSize)
	return &b
}}

// ValidRegisterPeer Confirm that ip is valid node
func ValidRegisterPeer(ip [4]byte) {
	ip = canonicalIP(ip) // trust is per transport source, tags may be handles
	PeersMutex.Lock()
	defer PeersMutex.Unlock()
	if n, ok := validPeersConnected[ip]; ok {
		if n < 3 {
			validPeersConnected[ip]++
		}
		return
	}
	validPeersConnected[ip] = common.ConnectionMaxTries

}

// NodeRegisterPeer Confirm that ip is valid node IP
func NodeRegisterPeer(ip [4]byte) {
	ip = canonicalIP(ip) // trust is per transport source, tags may be handles
	PeersMutex.Lock()
	defer PeersMutex.Unlock()
	if _, ok := nodePeersConnected[ip]; ok {
		validPeersConnected[ip] = common.ConnectionMaxTries
		return
	}
	nodePeersConnected[ip] = common.ConnectionMaxTries
}

// ReduceTrustRegisterPeer limit connections attempts needs to be peer lock
// ReduceTrustRegisterPeer records a protocol violation by ip and reports
// whether the source is now to be banned (S1-07: decided by the violation
// ledger, which survives reconnects). The caller holds PeersMutex and must
// release it before calling BanIP.
func ReduceTrustRegisterPeer(ip [4]byte) bool {
	ip = canonicalIP(ip) // trust is per transport source, tags may be handles
	// || bytes.Equal(ip[:2], InternalIP[:2])
	if bytes.Equal(ip[:], MyIP[:]) || bytes.Equal(ip[:], []byte{0, 0, 0, 0}) {
		return false
	}
	if _, ok := validPeersConnected[ip]; ok {
		validPeersConnected[ip]--
		if validPeersConnected[ip] <= 0 {
			delete(validPeersConnected, ip)
		}
	}
	return recordViolation(ip, time.Now())
}

func FullyDeleteConnection(tcpConn net.Conn) {
	PeersMutex.Lock()
	defer PeersMutex.Unlock()
	CloseAndRemoveConnection(tcpConn)
}

// parsePeerIP extracts the 4-byte IPv4 address from an accepted TCP connection's
// remote address.
func parsePeerIP(tcpConn *net.TCPConn) ([4]byte, error) {
	raddr := tcpConn.RemoteAddr().String()
	ra := strings.Split(raddr, ":")
	ips := strings.Split(ra[0], ".")
	var ip [4]byte
	if len(ips) != 4 {
		return ip, fmt.Errorf("invalid remote address: %s", raddr)
	}
	for i := 0; i < 4; i++ {
		num, err := strconv.Atoi(ips[i])
		if err != nil {
			return ip, fmt.Errorf("invalid IP address segment: %s", ips[i])
		}
		ip[i] = byte(num)
	}
	return ip, nil
}

// IsSelfIP reports whether ip refers to this node itself — either configured
// self address or IPv4 loopback. Self-connections (e.g. the self-nonce topic)
// dial our own listener, so the dial end and accept end are two ends of ONE TCP
// link that collide on the same (topic, ip) map key; they must not be treated
// as duplicate connections where the "old" one gets closed.
//
// It is equally the answer to "is this a peer?": a self-connection carries our
// own messages back to us, so counting it as a peer makes a node that is alone
// on the network look connected, and makes our own height claim look like a
// peer's.
func IsSelfIP(ip [4]byte) bool {
	return bytes.Equal(ip[:], MyIP[:]) ||
		bytes.Equal(ip[:], MyIPSelfNonce[:]) ||
		bytes.Equal(ip[:], []byte{127, 0, 0, 1})
}

// admitPeer runs the ban/rate-limit checks for an inbound connection BEFORE any
// handshake or connection registration happens. It does not touch tcpConnections.
// NP-C3: this gate must run first so an unauthenticated/banned peer never even
// reaches the handshake step.
func admitPeer(ip [4]byte) bool {
	if IsIPBanned(ip) {
		logger.GetLogger().Println("IP is BANNED", ip)
		return false
	}
	if !AllowConnectionFromIP(ip) {
		logger.GetLogger().Println("connection rate limit exceeded for", ip)
		banForConnectionRate(ip) // flat, never escalated (R24)
		return false
	}
	return true
}

// admitInbound is admitPeer for every topic but the self-nonce one, where
// a temporarily banned source is admitted (ruling R20): only this node
// itself passes the self-nonce handshake (NETWORK-04), and behind a hairpin
// NAT our own link arrives from the router's address, which another host
// behind the NAT can get banned. A BLACKLIST_IP address stays refused, and
// the connection rate limit applies without a ban.
func admitInbound(topic [2]byte, ip [4]byte) bool {
	if topic != SelfNonceTopic {
		return admitPeer(ip)
	}
	bannedIPMutex.RLock()
	black := blackListIPs[ip]
	bannedIPMutex.RUnlock()
	if black {
		logger.GetLogger().Println("IP is BLACKLISTED", ip)
		return false
	}
	if !AllowConnectionFromIP(ip) {
		logger.GetLogger().Println("connection rate limit exceeded for", ip)
		return false
	}
	return true
}

// publishAcceptedConn registers an accepted connection for sending/tracking.
// NP-C3: this MUST only be called AFTER the peer-auth handshake has succeeded
// on tcpConn, because publishing into tcpConnections makes the connection a
// live target for LoopSend — publishing before the handshake completes would
// let ordinary topic traffic interleave on the wire with handshake frames.
// It returns false, having closed tcpConn, when ip is a handle no longer
// assigned to peerID (evicted since the handshake allocated it, R8/M-2), or
// when the topic filled up during the handshake: Accept counts published
// connections alone, so the handshakes it let in below the cap would all
// publish past it (GHSA-64hr-qc3f-55mf). Replacing a peer's own entry adds
// none, and a whitelisted source is exempt, as in Accept.
func publishAcceptedConn(topic [2]byte, ip [4]byte, peerID common.Address, tcpConn net.Conn) bool {
	var topicipBytes [6]byte
	copy(topicipBytes[:], append(topic[:], ip[:]...))
	exempt := isWhitelisted(canonicalIP(ip))

	PeersMutex.Lock()
	defer PeersMutex.Unlock()

	// A handle evicted since the handshake allocated it may already belong
	// to another node: never register under it (R8). The peer redials.
	if handleNotOwnedBy(ip, peerID) {
		logger.GetLogger().Printf("peer handle %v was evicted during the handshake - connection closed", ip)
		tcpConn.Close()
		return false
	}

	if _, replaces := tcpConnections[topic][ip]; !replaces && !exempt &&
		len(tcpConnections[topic]) >= common.MaxInboundConnectionsPerTopic {
		logger.Limited().Println("inbound connection cap reached for topic during the handshake - connection closed")
		tcpConn.Close()
		return false
	}

	// Initialize the map for the topic if it doesn't exist
	if _, ok := tcpConnections[topic]; !ok {
		tcpConnections[topic] = make(map[[4]byte]net.Conn)
	}

	if _, ok := acceptedConnections[topic]; !ok {
		acceptedConnections[topic] = make(map[[4]byte]net.Conn)
	}

	// Replace only an older accepted/send stream. The generic map can currently
	// contain the peer's outbound/read stream; closing it here caused the
	// handshake -> EOF -> reconnect -> ban storm during simultaneous dialing.
	if oldConn, ok := tcpConnections[topic][ip]; ok {
		// For a self/loopback connection (the genesis node dialing its own
		// listener, e.g. the self-nonce topic) the "old" entry is the dial-side
		// end of the SAME physical TCP link: StartNewConnection reads from that
		// end (D) while LoopSend must write to this accepted end (A) for the
		// bytes to reach D's reader. Closing D here would tear down the dialer's
		// live receive loop and send both ends into an endless reconnect loop.
		// So only close a genuinely distinct old connection to a remote peer;
		// for self, just replace the map value (LoopSend then writes to A).
		if previousAccepted, accepted := acceptedConnections[topic][ip]; accepted && oldConn == previousAccepted && oldConn != tcpConn && !IsSelfIP(ip) {
			// Close the old connection before replacing it, so the other node's
			// outbound receive loop gets a clean EOF instead of lingering and
			// triggering repeated reconnections.
			oldConn.Close()
		}
		// Whatever the old entry was - an older accepted stream (closed
		// above), an outbound stream that keeps its receive loop, or the dial
		// end of our own loopback link - it is no longer a send path: stop its
		// sender and free its queue (NETWORK-03). Its receive side is untouched.
		if oldConn != tcpConn {
			stopSender(oldConn)
		}
	}

	// Register the accepted connection for sending. Trust counters are per
	// transport source (canonicalIP), while the map key may be a peer handle.
	tcpConnections[topic][ip] = tcpConn
	acceptedConnections[topic][ip] = tcpConn
	peersConnected[topicipBytes] = topic
	trustIP := canonicalIP(ip)
	validPeersConnected[trustIP] = common.ConnectionMaxTries
	nodePeersConnected[trustIP] = common.ConnectionMaxTries
	return true
}

// HasConnection reports whether a connection exists for exactly this
// (topic, key) - the lookup LoopSend's targeted send performs. A targeted
// message to a key with no connection is silently dropped there, so callers
// that must not lose a request check here first and pick another target.
func HasConnection(topic [2]byte, key [4]byte) bool {
	PeersMutex.RLock()
	defer PeersMutex.RUnlock()
	_, ok := tcpConnections[topic][key]
	return ok
}

// IsTransportConnected reports whether any connection on topic terminates at
// the given transport IP. Map keys may be virtual peer handles, so a plain map
// lookup by IP misses them; peer discovery uses this to decide whether a
// learned address still needs dialing.
func IsTransportConnected(topic [2]byte, ip [4]byte) bool {
	PeersMutex.RLock()
	defer PeersMutex.RUnlock()
	for key := range tcpConnections[topic] {
		if key == ip || canonicalIP(key) == ip {
			return true
		}
	}
	return false
}

func GetPeersConnected(topic [2]byte) map[[6]byte][2]byte {
	PeersMutex.RLock()
	defer PeersMutex.RUnlock()

	copyOfPeers := make(map[[6]byte][2]byte, len(peersConnected))
	for key, value := range peersConnected {
		if value == topic {
			copyOfPeers[key] = value
		}
	}

	return copyOfPeers
}

func GetIPsConnected() [][]byte {
	if PeersMutex.TryLock() {
		defer PeersMutex.Unlock()
		// Only return IPs that have at least one active TCP connection
		uniqueIPs := make(map[[4]byte]struct{})
		for _, connections := range tcpConnections {
			for ip := range connections {
				// Map keys may be virtual peer handles; peer discovery must
				// advertise DIALABLE transport addresses.
				if IsPeerHandle(ip) {
					real, ok := RealIPForHandle(ip)
					if !ok {
						continue
					}
					ip = real
				}
				// Never advertise our own addresses. Loopback in particular is
				// meaningless to anyone else: a peer that learns 127.0.0.1 from us
				// dials its OWN listener, ends up exchanging 'hi' with itself and
				// then treats its own height as a peer's.
				if IsSelfIP(ip) {
					continue
				}
				uniqueIPs[ip] = struct{}{}
			}
		}
		var ips [][]byte
		for ip := range uniqueIPs {
			ips = append(ips, ip[:])
		}
		PeersCount = len(ips)
		// return one random peer only
		if PeersCount > 0 {
			rn := rand.Intn(PeersCount)
			return [][]byte{ips[rn]}
		} else {
			return [][]byte{}
		}
	}
	return [][]byte{}
}

// maxInboundPerSource bounds the connections one transport IP may hold on a
// topic. It leaves room for a few nodes sharing one NAT address.
const maxInboundPerSource = 4

// inboundPerSourceCapReached reports whether ip already holds
// maxInboundPerSource connections on topic, counting handshakes in flight.
func inboundPerSourceCapReached(topic [2]byte, ip [4]byte) bool {
	PeersMutex.RLock()
	n := 0
	for key := range tcpConnections[topic] {
		if canonicalIP(key) == ip {
			n++
		}
	}
	PeersMutex.RUnlock()
	pendingHandshakesMutex.Lock()
	n += pendingHandshakesPerIP[ip]
	pendingHandshakesMutex.Unlock()
	return n >= maxInboundPerSource
}

// inboundCapReached reports whether the number of concurrent inbound connections
// already registered for topic has reached MaxInboundConnectionsPerTopic. NP-H2.
func inboundCapReached(topic [2]byte) bool {
	PeersMutex.RLock()
	defer PeersMutex.RUnlock()
	return len(tcpConnections[topic]) >= common.MaxInboundConnectionsPerTopic
}

func GetPeersCount() int {
	PeersMutex.RLock()
	defer PeersMutex.RUnlock()
	uniqueIPs := make(map[[4]byte]struct{})
	for _, connections := range tcpConnections {
		for ip := range connections {
			if !IsSelfIP(ip) {
				uniqueIPs[ip] = struct{}{}
			}
		}
	}
	return len(uniqueIPs)
}

// CountPeersOnTopic returns how many distinct remote peers we hold a connection
// to on topic. The self-connection is not counted: it can only echo our own
// messages back, so a node whose only "peer" is itself has nobody to sync from
// and must keep re-dialling its bootstrap peers.
func CountPeersOnTopic(topic [2]byte) int {
	PeersMutex.RLock()
	defer PeersMutex.RUnlock()
	n := 0
	for ip := range tcpConnections[topic] {
		if !IsSelfIP(ip) {
			n++
		}
	}
	return n
}

func LookUpForNewPeersToConnect(chanPeer chan []byte) {
	for {
		var newPeers [][]byte

		PeersMutex.Lock()
		for topicip, topic := range peersConnected {
			_, ok := oldPeers[topicip]
			if ok == false {
				oldPeers[topicip] = topic
				peerCopy := make([]byte, len(topicip))
				copy(peerCopy, topicip[:])
				newPeers = append(newPeers, peerCopy)
			}
		}
		for topicip := range oldPeers {
			_, ok := peersConnected[topicip]
			if ok == false {
				delete(oldPeers, topicip)
			}
		}
		PeersMutex.Unlock()

		// Send notifications outside the lock to avoid blocking LoopSend
		for _, peer := range newPeers {
			chanPeer <- peer
		}

		time.Sleep(time.Second * 1)
	}
}
