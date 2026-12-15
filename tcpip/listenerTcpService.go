package tcpip

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// peerSendBufferBytes is the send buffer (SO_SNDBUF) requested on every peer
// socket but the self-nonce link (stage 3B, design section 5 item 1). Stage
// 3A's minimum-rate rule (writeMinRate after writeRateGrace, sender.go) cuts
// a peer that stops reading only once the kernel stops taking our bytes, and
// with send autotuning that is up to 4 MiB (tcp_wmem's maximum) later: about
// 250 s. Linux caps the request at net.core.wmem_max and doubles it (about
// 416 KiB with the default 212992, 1 MiB with a larger wmem_max), and about
// half of it is payload, so such a reader is cut after roughly 25-75 s. The
// socket loses send autotuning: on a long path the rate is bounded by about
// buffer / round-trip time, still above what a 12 MB answer needs within its
// size-based deadline.
const peerSendBufferBytes = 512 * 1024

// tuneTCPConn sets the TCP options of a raw peer socket before its handshake:
// keepalive with a 30 s period on every topic, and the send buffer cap on
// every topic but SelfNonceTopic, with the user timeout (peerUserTimeout)
// beside it. The self-nonce link carries the node's own
// nonces back to itself (the production trigger) and is recognised by its
// topic, never by address (it always dials 127.0.0.1). A failure is logged and the connection goes on.
func tuneTCPConn(c *net.TCPConn, topic [2]byte) {
	if err := c.SetKeepAlive(true); err != nil {
		logger.GetLogger().Printf("tcp keepalive on topic %c%c: %v", topic[0], topic[1], err)
	}
	if err := c.SetKeepAlivePeriod(30 * time.Second); err != nil {
		logger.GetLogger().Printf("tcp keepalive period on topic %c%c: %v", topic[0], topic[1], err)
	}
	if topic == SelfNonceTopic {
		return
	}
	if err := c.SetWriteBuffer(peerSendBufferBytes); err != nil {
		logger.GetLogger().Printf("tcp send buffer on topic %c%c: %v", topic[0], topic[1], err)
	}
	if err := setUserTimeout(c); err != nil {
		logger.GetLogger().Printf("tcp user timeout on topic %c%c: %v", topic[0], topic[1], err)
	}
}

// peerUserTimeout bounds how long data sent to a peer may stay
// unacknowledged before the kernel closes the connection (TCP_USER_TIMEOUT,
// Linux). Without it a peer that stopped acknowledging - a broken uplink, a
// NAT that dropped the mapping - kept the socket open for the kernel's
// ~15 min of retransmissions: small frames such as header requests still fit
// the send buffer, so neither the sender's write deadlines nor keepalive
// (idle links only) noticed, and everything sent on that topic was lost
// (testnet 2026-12-14: an inbound sync link at RTO 41.8 s swallowed every
// header request). A closed link is re-dialled as any other. A peer that
// reads slowly still acknowledges and is judged by the minimum-rate rule
// (sender.go), not by this bound.
const peerUserTimeout = 30 * time.Second

var ChanPeer = make(chan []byte, 50)

var (
	dialingMutex sync.Mutex
	dialing      = make(map[[6]byte]dialState)
)

// dialKey is the dialing table's key of one (topic, address) lifecycle.
func dialKey(topic [2]byte, ip [4]byte) [6]byte {
	var key [6]byte
	copy(key[:2], topic[:])
	copy(key[2:], ip[:])
	return key
}

// quietConnTimeout is how long an outbound connection may deliver nothing
// before it is declared dead and torn down. A peer lost to a NAT-mapping drop
// or a silent reboot produces no EOF and no read error - just an endless run of
// 30s read timeouts - so without this guard the receive loop spins forever,
// the dialing dedup blocks every reconnection attempt ("connection already
// active or pending"), and requests sent to the stale connection vanish. In a
// syncing node that shows up as transactions that never arrive and a sync
// wedged on the same height until restart. Every live topic carries traffic
// far more often than this (sync 'hi' each second, nonces each block).
const quietConnTimeout = 3 * time.Minute

// RecycleTopicConnection tears down every connection to ref's key on topic and
// asks discovery to re-establish it. This is the recovery of last resort for a
// half-dead link: the local receive loop may be perfectly healthy while the
// PEER's send side points at a stale stream (e.g. left over from our earlier
// restart), in which case its replies never arrive and nothing on our side
// times out. A fresh dial forces the peer to register a new stream for us.
//
// ref is the key as the caller remembered it, with the node id it belonged to
// then (stage 3B, design section 5 item 4): a handle evicted and handed to
// another node since is left alone - nothing closed, no re-dial asked, one log
// line - checked and closed under one PeersMutex hold. A transport-IP key is
// recycled as before.
func RecycleTopicConnection(topic [2]byte, ref PeerRef) bool {
	ip := ref.Key
	PeersMutex.Lock()
	if handleNotOwnedBy(ref.Key, ref.Owner) {
		PeersMutex.Unlock()
		logStaleHandle("recycle", topic, ref)
		return false
	}
	deletedIP := closeAndRemovePeerTopicLocked(topic, ip)
	PeersMutex.Unlock()
	logger.GetLogger().Printf("recycling connection to %s on topic %c%c", PeerLabel(ip), topic[0], topic[1])
	queued := false
	for _, d := range deletedIP {
		select {
		case ChanPeer <- d:
			queued = true
		default:
			logger.GetLogger().Println("NP-M2: ChanPeer full, dropping peer notification")
		}
	}
	if len(deletedIP) == 0 {
		select {
		case ChanPeer <- append(topic[:], ip[:]...):
			queued = true
		default:
			logger.GetLogger().Println("NP-M2: ChanPeer full, dropping peer notification")
		}
	}
	return queued
}

// DropTopicConnection closes and unregisters every connection to ref's key on
// topic and - unlike RecycleTopicConnection - does NOT ask discovery to
// re-establish it. Like the recycle it acts only while the key still belongs
// to ref.Owner, checked and closed under one PeersMutex hold.
//
// This is for turning a peer away on purpose: one whose genesis block is not
// ours has nothing we want, now or on retry. Recycling such a peer would dial it
// straight back and spin.
func DropTopicConnection(topic [2]byte, ref PeerRef) {
	// Deliberately silent on success. The only caller drops a peer once per
	// rejected message — roughly once a second for a peer that keeps
	// reconnecting — while the line explaining WHY is throttled to once per
	// ten minutes. That left the log full of unexplained drops and the
	// explanation almost never visible: the noise was unthrottled and the
	// signal was not. The caller now logs both together, under one throttle.
	PeersMutex.Lock()
	stale := handleNotOwnedBy(ref.Key, ref.Owner)
	if !stale {
		closeAndRemovePeerTopicLocked(topic, ref.Key)
	}
	PeersMutex.Unlock()
	if stale {
		logStaleHandle("drop", topic, ref)
	}
}

// logStaleHandle reports a recycle or drop left undone because its handle
// belongs to another node now: one line, nobody charged.
func logStaleHandle(action string, topic [2]byte, ref PeerRef) {
	logger.GetLogger().Printf("not doing the %s of %v on topic %c%c: the handle belongs to another node than %x now",
		action, ref.Key, topic[0], topic[1], ref.Owner.GetBytes()[:6])
}

// closeAndRemovePeerTopic closes and unregisters whatever connection is stored
// for (topic, ip) - outbound or accepted. See closeAndRemovePeerTopicLocked.
func closeAndRemovePeerTopic(topic [2]byte, ip [4]byte) [][]byte {
	PeersMutex.Lock()
	defer PeersMutex.Unlock()
	return closeAndRemovePeerTopicLocked(topic, ip)
}

// closeAndRemovePeerTopicLocked is closeAndRemovePeerTopic for a caller that
// holds PeersMutex (its owner check and the close under one hold). Used on
// quiet-death too, where the whole peer went silent: keeping a
// possibly-equally-dead accepted stream as the send path would make the fresh
// dial reuse it and keep sending into the void. Closing a socket does not
// block (as in every CloseAndRemoveConnection under PeersMutex).
func closeAndRemovePeerTopicLocked(topic [2]byte, ip [4]byte) [][]byte {
	deletedIP := [][]byte{}
	if conn, ok := tcpConnections[topic][ip]; ok {
		deletedIP = CloseAndRemoveConnection(conn)
	}
	if accepted, ok := acceptedConnections[topic][ip]; ok {
		accepted.Close()
		stopSender(accepted)
		delete(acceptedConnections[topic], ip)
	}
	// The outbound receive loop's stream is in tcpConnections only when nothing
	// occupied the slot at dial time; close it explicitly so the loop wakes up
	// (read error) and re-dials a fresh, re-handshaken stream in place. Without
	// this a recycle left the loop alive on the old stream, holding the dialing
	// dedup slot and blocking every reconnection attempt.
	if oc, ok := outboundConns[topic][ip]; ok {
		oc.Close()
		stopSender(oc)
		delete(outboundConns[topic], ip)
	}
	return deletedIP
}

// listenerFatal stops the node when a topic's port cannot be bound; a
// variable so a test can catch it.
var listenerFatal = func(msg string) { logger.GetLogger().Fatal(msg) }

func StartNewListener(topic [2]byte) {

	port := portOf(topic)
	conn, err := Listen(listenIPOf(topic), port)
	if err != nil {
		listenerFatal(fmt.Sprintf("FATAL: cannot listen on TCP port %d (topic %c%c): %v - is another node running, or is the port taken?", port, topic[0], topic[1], err))
		return
	}
	defer conn.Close()
	defer closeTopicConnections(topic)
	for {
		select {
		case <-Quit:
			logger.GetLogger().Println("Should exit StartNewListener")
			return
		default:
			conn.SetDeadline(time.Now().Add(time.Second))
			_, err := Accept(topic, conn)
			if err != nil {
				var netErr net.Error
				if errors.As(err, &netErr) && netErr.Timeout() {
					continue
				}
				logger.GetLogger().Println(err)
				continue
			}
		}
	}
}

// closeTopicConnections closes every connection registered for sending on
// topic and stops its sender (listener shutdown).
func closeTopicConnections(topic [2]byte) {
	PeersMutex.Lock()
	defer PeersMutex.Unlock()
	for _, tcpConn := range tcpConnections[topic] {
		if tcpConn == nil {
			continue
		}
		tcpConn.Close()
		stopSender(tcpConn)
	}
}

type connEntry struct {
	ip   [4]byte
	conn net.Conn
}

func LoopSend(sendChan <-chan []byte, topic [2]byte) {
	for {
		select {
		case s := <-sendChan:
			if len(s) <= 4 {
				logger.GetLogger().Println("wrong message", topic)
				continue
			}
			dispatch(topic, s)
		case <-Quit:
			logger.GetLogger().Println("Should exit LoopSend")
			stopTopicSenders(topic)
			return
		}
		// NP-C2: no default case — the select blocks until sendChan or Quit is
		// ready instead of busy-spinning at 100% CPU.
	}
}

// dispatch picks the targets of one outbound message (its first four bytes:
// 0.0.0.0 broadcasts, any other address is the one peer) and enqueues the
// frame, encoded once, on each target's connection queue (NETWORK-03). It
// writes nothing itself: a peer that stops reading delays only its own queue.
// It returns the shared frame (nil when there was no target).
func dispatch(topic [2]byte, s []byte) *sharedFrame {
	var ipr [4]byte
	copy(ipr[:], s[:4])

	// Snapshot connections under RLock — no I/O and no queueing under it.
	var targets []connEntry
	PeersMutex.RLock()
	if bytes.Equal(ipr[:], []byte{0, 0, 0, 0}) {
		for k, tcpConn0 := range tcpConnections[topic] {
			// Broadcasts go to peers, never back into our own listener:
			// a self-connection would hand us our own 'hi' and let the
			// node treat itself as a peer that is ahead of it. The
			// self-nonce path sends to itself directly, not by broadcast.
			if IsSelfIP(k) {
				continue
			}
			// Trust counters are keyed by transport IP; the map key may
			// be a peer handle - translate before the trust lookup, or
			// every handle-keyed peer silently drops out of broadcasts.
			if _, ok := validPeersConnected[canonicalIP(k)]; ok {
				targets = append(targets, connEntry{k, tcpConn0})
			} else {
				logger.GetLogger().Println("when send to all, ignore connection", k)
			}
		}
	} else if tcpConn, ok := unicastTargetLocked(topic, ipr); ok {
		// One addressing rule for every unicast (EnqueueUnicast too).
		targets = append(targets, connEntry{ipr, tcpConn})
	} else if _, trusted := validPeersConnected[canonicalIP(ipr)]; !trusted {
		logger.GetLogger().Println("ignore when send to ", ipr)
	}
	PeersMutex.RUnlock()

	if len(targets) == 0 {
		if topic == SelfNonceTopic {
			noSelfLinkLog()
		}
		return nil
	}
	f := newSharedFrame(s[4:])
	for _, t := range targets {
		if t.conn != nil {
			enqueue(topic, t.ip, t.conn, f)
		}
	}
	return f
}

// dialPeer opens the TCP connection of an outbound dial, given at most the
// handshake's own deadline (handshakeTimeout, 10 s) to connect (NP-H12,
// LEDGER-09). Without it a blackholed address held the dial - and the
// discovery slot it was started under - for the kernel's SYN retries, about
// two minutes per attempt and 6.5 minutes over the three attempts.
func dialPeer(addr *net.TCPAddr) (*net.TCPConn, error) {
	_, _, deadline := currentHandshakeTimeouts()
	c, err := net.DialTimeout("tcp", addr.String(), deadline)
	if err != nil {
		return nil, err
	}
	return c.(*net.TCPConn), nil
}

func StartNewConnection(ip [4]byte, receiveChan chan []byte, topic [2]byte) {
	// Reconnect notifications may carry a virtual peer handle (the key its dead
	// connection was registered under); dialing needs the transport address.
	if IsPeerHandle(ip) {
		real, ok := RealIPForHandle(ip)
		if !ok {
			logger.GetLogger().Printf("no transport address known for peer handle %v - cannot dial", ip)
			select {
			case receiveChan <- []byte("EXIT"):
			default:
			}
			return
		}
		ip = real
	}
	if why := beginDial(topic, ip); why != "" {
		logger.GetLogger().Printf("%s for topic %c%c peer %v", why, topic[0], topic[1], ip)
		select {
		case receiveChan <- []byte("EXIT"):
		default:
		}
		return
	}
	defer endDial(topic, ip)
	// Every terminal path must release the subscriber. Previously resolve,
	// rate-limit, dial and handshake failures returned silently, leaving a busy
	// subscriber goroutine behind and enabling overlapping retry lifecycles.
	defer func() {
		select {
		case receiveChan <- []byte("EXIT"):
		default:
		}
	}()
	port := portOf(topic)
	ipport := fmt.Sprintf("%d.%d.%d.%d:%d", ip[0], ip[1], ip[2], ip[3], port)
	if bytes.Equal(ip[:], []byte{127, 0, 0, 1}) {
		ipport = fmt.Sprintf(":%d", port)
	}

	tcpAddr, err := net.ResolveTCPAddr("tcp", ipport)
	if err != nil {
		logger.GetLogger().Printf("Failed to resolve TCP address for %s: %v", ipport, err)
		return
	}

	if IsIPBanned(ip) {
		logger.GetLogger().Printf("peer %s is banned or blacklisted; skipping dial", ipport)
		return
	}

	if !AllowConnectionFromIP(ip) {
		logger.GetLogger().Printf("connection rate limit exceeded for %s; skipping dial", ipport)
		return
	}

	var tcpConn *net.TCPConn
	maxRetries := 3
	for i := 0; i < maxRetries; i++ {
		tcpConn, err = dialPeer(tcpAddr)
		if err == nil {
			break
		}
		logger.GetLogger().Printf("Connection attempt %d to %s failed: %v", i+1, ipport, err)

		time.Sleep(time.Second * 2)

	}

	if err != nil {
		logger.GetLogger().Printf("Failed to establish connection to %s after %d attempts: %v", ipport, maxRetries, err)
		return
	}
	// The same TCP options as the accepted path and the in-loop re-dial
	// (tuneTCPConn): keepalive, so the kernel notices a vanished peer instead
	// of buffering writes forever, and the send buffer cap (stage 3B) except on
	// the self-nonce link - set before the handshake.
	tuneTCPConn(tcpConn, topic)
	logger.GetLogger().Printf("Connection successful to %s topic %c%c", ipport, topic[0], topic[1])

	// NP-C3: run the peer-auth handshake on the freshly dialed connection BEFORE
	// it is published into tcpConnections and BEFORE the receive loop below reads
	// anything from it. tcpConn is only known to this goroutine at this point —
	// it is not yet reachable by LoopSend (which sends to whatever is already in
	// tcpConnections[topic]) or by any other receive loop — so there is no
	// reader/writer racing the handshake frames on this stream.
	self, idErr := localHandshakeIdentity()
	if idErr != nil {
		logger.GetLogger().Println("handshake: cannot build identity:", idErr)
		tcpConn.Close()
		return
	}
	peerID, sKeys, hsErr := HandshakeInitiator(tcpConn, self, topic)
	if hsErr != nil {
		tcpConn.Close()
		if errors.Is(hsErr, ErrHandshakeNotSelf) {
			logger.GetLogger().Printf("WARNING: self-nonce address %s is answered by another node - link refused (another process on this host answers 127.0.0.1:17023): %v", ipport, hsErr)
			return
		}
		logger.GetLogger().Println("outbound handshake failed with", ipport, ":", hsErr)
		// Only a signature that fails under the presented key and an
		// oversized frame charge the peer (stage 3B, typed). EOF, reset,
		// timeout and every other refusal end this lifecycle without a ban.
		if handshakePenalised(hsErr) {
			BanIP(ip)
		}
		return
	}
	logPeerAuthenticated(topic, ip, peerID)
	// NETWORK-04: our self-nonce link must reach this node itself, judged by
	// the authenticated node id. Another node answering our self-nonce
	// address (a NAT forwarding it elsewhere) is refused, without a ban.
	if topic == SelfNonceTopic && !bytes.Equal(peerID.GetBytes(), self.Address.GetBytes()) {
		logger.GetLogger().Printf("WARNING: self-nonce address %s is answered by another node %x - link refused (another process on this host answers 127.0.0.1:17023)", ipport, peerID.GetBytes())
		tcpConn.Close()
		return
	}
	// Register and tag this connection under the authenticated peer's handle,
	// so two nodes sharing one transport IP stay two distinct peers. Dialing,
	// trust, bans and rate limits keep using the transport ip.
	key := connKeyFor(peerID, ip)

	// Task 3: wrap the raw, now-authenticated stream in the AEAD record layer.
	// tcpConn stays the raw *net.TCPConn (used for dial/re-dial and Close);
	// conn is the net.Conn actually stored/sent/received on from here on.
	// Use the session keys the handshake just returned directly — routing them
	// through a shared (topic, ip)-keyed map would collide with the concurrent
	// responder handshake on a self-connection (genesis node dialing itself on
	// 127.0.0.1), clobbering the directional keys and breaking decryption.
	if sKeys == nil {
		logger.GetLogger().Println("outbound handshake: no session keys derived for", ip)
		tcpConn.Close()
		return
	}
	conn, err := newEncryptedConn(tcpConn, sKeys)
	if err != nil {
		logger.GetLogger().Println("outbound handshake: failed to wrap connection:", err)
		tcpConn.Close()
		return
	}

	outboundStoredInMap, registered := registerDialedOutbound(topic, key, ip, peerID, conn)
	if !registered {
		// The handle was evicted since the handshake allocated it (R8): it
		// may belong to another node already.
		logger.GetLogger().Printf("peer handle %v was evicted during the handshake with %s - connection closed", key, ipport)
		conn.Close()
		return
	}

	// key and conn are re-assigned on in-loop re-dials; the closure reads their
	// final values, so it always unregisters the stream this loop last used.
	defer func() {
		PeersMutex.Lock()
		if c, ok := outboundConns[topic][key]; ok && c == conn {
			delete(outboundConns[topic], key)
		}
		PeersMutex.Unlock()
	}()

	reconnectionTries := 0

	// cleanupOutbound closes the outbound connection and triggers reconnection.
	// If the outbound conn is not in tcpConnections, we close it directly and
	// send a ChanPeer notification to trigger re-establishment.
	cleanupOutbound := func() {
		PeersMutex.Lock()
		if outboundStoredInMap {
			deletedIP := CloseAndRemoveConnection(conn)
			PeersMutex.Unlock()
			// A recycle may have already removed this connection from the maps,
			// making deletedIP empty — the reconnect notification must still go
			// out, or this exit is the end of the lifecycle and the topic stays
			// down until the peer happens to dial us.
			if len(deletedIP) == 0 {
				deletedIP = [][]byte{append(topic[:], ip[:]...)}
			}
			for _, d := range deletedIP {
				select {
				case ChanPeer <- d:
				default:
					logger.GetLogger().Println("NP-M2: ChanPeer full, dropping peer notification")
				}
			}
		} else {
			if conn != nil {
				conn.Close()
				stopSender(conn)
			}
			PeersMutex.Unlock()
			// Notify to re-establish the receive connection
			select {
			case ChanPeer <- append(topic[:], ip[:]...):
			default:
				logger.GetLogger().Println("NP-M2: ChanPeer full, dropping peer notification")
			}
		}
	}

	defer func() {
		if r := recover(); r != nil {
			logger.GetLogger().Printf("Recovered from panic in connection to %v: %v", ip, r)
			receiveChan <- []byte("EXIT")
			cleanupOutbound()
		}
	}()

	// notifyReconnect asks discovery to start a fresh lifecycle for this peer and
	// topic. Every terminal path that is not a deliberate ban must call it (or
	// cleanupOutbound, which notifies itself) — this goroutine owns the dialing
	// dedup slot, so if it exits silently nothing ever re-dials the peer.
	notifyReconnect := func() {
		select {
		case ChanPeer <- append(topic[:], ip[:]...):
		default:
			logger.GetLogger().Println("NP-M2: ChanPeer full, dropping peer notification")
		}
	}

	fa := frameAssembler{topic: topic}
	// Audit 2026-12-15 B4: a link we dialled bounds a partial frame as an
	// accepted one does - the same deadline from the frame's first byte
	// (frameDeadline) and the same per-topic budget, which counts both
	// directions. The budget only marks this holder: the loop wakes at
	// least once a partialWindow while it buffers a large frame and ends
	// its own lifecycle then (conn is this goroutine's to close).
	partial := &partialHolder{key: key, close: func() {}}
	defer releasePartial(topic, partial)
	// partialVerdict says why the link must go after a read or a timeout:
	// its frame is overdue, or the topic's budget picked it. "" - neither.
	partialVerdict := func() string {
		if fa.overdue(frameNow()) {
			size, known := fa.declaredSize()
			return fmt.Sprintf("left a frame incomplete past its deadline (declared %d bytes, header complete %v)", size, known)
		}
		if notePartial(topic, partial, &fa) || enforcePartialBudget(topic, partial, frameNow()) {
			return "holds the partial frame the topic's budget closes"
		}
		return ""
	}

	// lastData tracks the last moment ANY bytes arrived on this connection, so a
	// silently dead peer (NAT drop, hard reboot - no EOF, no error, only read
	// timeouts) is detected instead of spinning here forever while the dialing
	// dedup blocks every reconnection. Self/loopback connections are exempt: they
	// cannot die to a NAT and may be legitimately quiet.
	lastData := time.Now()
	// dropPartial is set after a read whose frame state ends the link.
	dropPartial := ""

	for {
		select {
		case <-Quit:
			PeersMutex.Lock()
			CloseAndRemoveConnection(conn)
			PeersMutex.Unlock()
			return
		default:
			// Wake up for the partial frame's deadline, and at least once a
			// window while it counts against the budget (B4).
			wait := acceptedIdleReadWait
			if fa.inFrame() && cap(fa.buf) > smallFrameBytes {
				wait = min(wait, partialWindow)
			}
			if due, ok := fa.dueBy(); ok {
				if rem := due.Sub(frameNow()) + 10*time.Millisecond; rem < wait {
					wait = max(rem, 50*time.Millisecond)
				}
			}
			r := receiveWithin(conn, wait)
			if r == nil || dropPartial != "" {
				why := dropPartial
				if why == "" {
					why = partialVerdict()
				}
				quiet := !IsSelfIP(ip) && time.Since(lastData) > quietConnTimeout
				if why != "" || quiet {
					if why != "" {
						// No penalty: a slow link is no offence (NETWORK-05).
						logger.GetLogger().Printf("%v on topic %c%c %s - connection closed, re-dial through discovery",
							ip, topic[0], topic[1], why)
					} else {
						logger.GetLogger().Printf("no data from %v on topic %c%c for %s - dropping dead connection and reconnecting",
							ip, topic[0], topic[1], time.Since(lastData).Truncate(time.Second))
					}
					deletedIP := closeQuietOutbound(topic, key, peerID, conn)
					receiveChan <- []byte("EXIT")
					for _, d := range deletedIP {
						select {
						case ChanPeer <- d:
						default:
							logger.GetLogger().Println("NP-M2: ChanPeer full, dropping peer notification")
						}
					}
					// Ask discovery to re-establish this exact (topic, ip) even if
					// the map held nothing to delete.
					if len(deletedIP) == 0 {
						select {
						case ChanPeer <- append(topic[:], ip[:]...):
						default:
							logger.GetLogger().Println("NP-M2: ChanPeer full, dropping peer notification")
						}
					}
					return
				}
				continue
			}
			if bytes.Equal(r, []byte("<-BAD->")) {
				// KEYS-06: a record failed authentication (or declared an
				// invalid length); the stream is broken for good. End this
				// lifecycle as "<-CLS->" does: the stream is unregistered by
				// pointer and its sender stopped, and discovery re-dials
				// through ChanPeer with its cooldown and admission checks -
				// never an in-place re-dial a corrupter could drive at will.
				// Nobody is charged: an on-path corrupter must not get an
				// honest peer banned.
				logger.GetLogger().Printf("record from %v on topic %c%c failed authentication - connection closed, re-dial through discovery",
					ip, topic[0], topic[1])
				receiveChan <- []byte("EXIT")
				cleanupOutbound()
				// Also when it was no longer registered (someone else
				// removed it first): the stream is closed and its sender
				// stopped either way.
				conn.Close()
				stopSender(conn)
				return
			}
			// Throttled to once a second: this runs per 1KB fragment, and a
			// 3MB message would otherwise take the shared lock ~3000 times.
			if time.Since(lastData) >= time.Second {
				NoteInbound(topic, ip)
			}
			lastData = time.Now()
			if bytes.Equal(r, []byte("<-ERR->")) {
				if reconnectionTries > common.ConnectionMaxTries {
					logger.GetLogger().Println("error in read. Closing connection", ip, string(r))
					conn.Close()
					stopSender(conn)
					if bannedForTopic(topic, ip) {
						// S2: no link to a banned address comes back while
						// its ban runs - no in-place re-dial, no notification.
						// The operator's peers are re-dialled by their keeper
						// once the ban is over, others by discovery.
						logger.GetLogger().Printf("%v is banned - its link on topic %c%c ends without a re-dial", ip, topic[0], topic[1])
						PeersMutex.Lock()
						CloseAndRemoveConnection(conn)
						PeersMutex.Unlock()
						receiveChan <- []byte("EXIT")
						return
					}
					tcpConn, err = dialPeer(tcpAddr)
					if err != nil {
						logger.GetLogger().Printf("Connection attempt to %s failed: %v", ipport, err.Error())
						// The old stream is closed: unregister it by pointer
						// (a newer connection another lifecycle registered
						// under the key stays), or it stays the send path and,
						// on the self-nonce topic, hides the dead link from
						// the supervisor (selfNonceLinkNeedsDial).
						PeersMutex.Lock()
						CloseAndRemoveConnection(conn)
						PeersMutex.Unlock()
						// Reconnection failed — exit cleanly, but explicitly ask
						// discovery to retry: this goroutine holds the dialing
						// slot, so nobody else could have started a lifecycle.
						notifyReconnect()
						receiveChan <- []byte("EXIT")
						return
					}
					tuneTCPConn(tcpConn, topic)
					// NP-C3: the re-dial produced a brand-new TCP stream, so it
					// must be re-authenticated with a fresh handshake before the
					// receive loop resumes reading from it — otherwise an
					// unauthenticated stream would be trusted just like the
					// original, already-handshaken connection.
					rePeerID, sKeys, hsErr := HandshakeInitiator(tcpConn, self, topic)
					if errors.Is(hsErr, ErrHandshakeNotSelf) || hsErr == nil && topic == SelfNonceTopic && !bytes.Equal(rePeerID.GetBytes(), self.Address.GetBytes()) {
						// NETWORK-04, as on the first dial (the handshake
						// refuses another node itself since stage 3B; the
						// id check stays as defence in depth).
						logger.GetLogger().Printf("WARNING: self-nonce address %s is answered by another node %x - link refused (%v)", ipport, rePeerID.GetBytes(), hsErr)
						tcpConn.Close()
						PeersMutex.Lock()
						CloseAndRemoveConnection(conn)
						PeersMutex.Unlock()
						// The self link was up before: ask for it again
						// (cooldown in the discovery loop), or one transient
						// misroute would leave it down until restart (M-3).
						notifyReconnect()
						receiveChan <- []byte("EXIT")
						return
					}
					if hsErr != nil {
						logger.GetLogger().Println("re-dial handshake failed with", ipport, ":", hsErr)
						tcpConn.Close()
						// The old stream is closed: unregister it, as the
						// refusal above does. Since stage 3B a self-nonce
						// address answered by another node ends here (that
						// node refuses our key and closes); a stale entry
						// would hide the missing link from the self-nonce
						// supervisor (selfNonceLinkNeedsDial).
						PeersMutex.Lock()
						CloseAndRemoveConnection(conn)
						PeersMutex.Unlock()
						if handshakePenalised(hsErr) {
							BanIP(ip)
						} else {
							// Transport-level failure, not abuse: retry later.
							notifyReconnect()
						}
						receiveChan <- []byte("EXIT")
						return
					} else {
						// Task 3: re-wrap the re-dialed raw stream with the fresh
						// session keys before the receive loop resumes reading —
						// the old encryptedConn (and its counters) belonged to the
						// now-closed connection and must not be reused. Use the keys
						// the handshake just returned directly (a shared (topic, ip)
						// map would collide with the concurrent responder handshake
						// on a self-connection).
						if sKeys == nil {
							logger.GetLogger().Println("re-dial handshake: no session keys derived for", ip)
							tcpConn.Close()
							PeersMutex.Lock()
							CloseAndRemoveConnection(conn) // the old, closed stream, by pointer
							PeersMutex.Unlock()
							notifyReconnect()
							receiveChan <- []byte("EXIT")
							return
						}
						newConn, wrapErr := newEncryptedConn(tcpConn, sKeys)
						if wrapErr != nil {
							logger.GetLogger().Println("re-dial handshake: failed to wrap connection:", wrapErr)
							tcpConn.Close()
							PeersMutex.Lock()
							CloseAndRemoveConnection(conn) // the old, closed stream, by pointer
							PeersMutex.Unlock()
							notifyReconnect()
							receiveChan <- []byte("EXIT")
							return
						}
						newKey := connKeyFor(rePeerID, ip)
						stored, registered := registerRedialedOutbound(topic, key, newKey, rePeerID, conn, newConn, outboundStoredInMap)
						if !registered {
							// newKey was evicted since the handshake allocated
							// it (R8): give the old registration up and let
							// discovery start afresh.
							newConn.Close()
							receiveChan <- []byte("EXIT")
							cleanupOutbound()
							return
						}
						outboundStoredInMap = stored
						conn = newConn
						key = newKey
						peerID = rePeerID
					}
					reconnectionTries = 0
					lastData = time.Now() // fresh stream - restart the quiet clock
					// A fresh stream starts at a frame boundary; stale partial
					// bytes from the dead socket must not prefix it.
					fa = frameAssembler{topic: topic}
					continue
				}
				reconnectionTries++
				time.Sleep(time.Millisecond * 10)
				continue
			}
			if bytes.Equal(r, []byte("<-CLS->")) {
				receiveChan <- []byte("EXIT")
				cleanupOutbound()
				return

			}
			if handleNotOwnedBy(key, peerID) {
				// Evicted, or the entry taken over by another lifecycle: the
				// handle may be another node's already - nothing read here
				// may be tagged with it. Our stream is closed here (an
				// eviction closed it already; a takeover did not, and the
				// peer could keep it busy forever), without a penalty; the
				// read error that follows re-dials (R8).
				dropStaleOutboundStream(topic, key, conn)
				continue
			}
			reconnectionTries = 0 // NP-M4: a real frame arrived — the connection is healthy, so reset the consecutive-error counter (was reset on a fixed iteration cadence)
			//if bytes.Equal(r, []byte("WAIT")) {
			//	waitChan <- topic[:]
			//	continue
			//}

			// Framing via the shared assembler: delimiters are found INSIDE the
			// buffer, so back-to-back messages on a busy stream all survive
			// (the old chunk-end-only check glued and lost most of them).
			fa.noteBytes(len(r), frameNow())
			payloads, viol := fa.push(r)
			if viol {
				PeersMutex.Lock()
				ban := ReduceTrustRegisterPeer(ip)
				PeersMutex.Unlock()
				if ban {
					BanIP(ip)
					receiveChan <- []byte("EXIT")
					return
				}
			}
			for _, m := range payloads {
				// The message head is the first two bytes of the body; reading
				// it pre-parse lets the limiter tell sync traffic from gossip.
				var head [2]byte
				if len(m) >= 2 {
					copy(head[:], m[:2])
				}
				if allowed, penalise := CheckMessageRate(ip, head); !allowed {
					// Excess past the first in this window is dropped quietly.
					if !penalise {
						continue
					}
					logger.GetLogger().Printf("message rate limit exceeded for %v (head %q)", ip, string(head[:]))
					PeersMutex.Lock()
					ban := ReduceTrustRegisterPeer(ip)
					PeersMutex.Unlock()
					if ban {
						BanIP(ip)
						receiveChan <- []byte("EXIT")
						return
					}
					continue // drop this message; do not dispatch
				}
				receiveChan <- append(key[:], m...)
			}
			// The clock of a frame that began in this read starts after our
			// own handling of it, as on the accepted side.
			fa.noteClock(frameNow())
			dropPartial = partialVerdict()
		}
	}
}

// closeQuietOutbound ends an outbound stream of peerID under key whose peer
// went quiet. While key still belongs to peerID, everything under it on topic
// goes (closeAndRemovePeerTopicLocked; the removed send paths are returned for
// the re-dial notifications); a handle evicted and maybe handed to another
// node since loses only our own stream, by pointer - never what the other node
// holds there. The ownership check and the removal are under ONE PeersMutex
// hold (stage 3B, design section 5 item 4): an eviction and reuse between the
// two used to let the removal close the new owner's connections. conn itself
// is closed and its sender stopped after the lock. Caller holds no lock and
// sends the ChanPeer notifications.
func closeQuietOutbound(topic [2]byte, key [4]byte, peerID common.Address, conn net.Conn) [][]byte {
	var deleted [][]byte
	PeersMutex.Lock()
	if handleNotOwnedBy(key, peerID) {
		CloseAndRemoveConnection(conn)
		if c, ok := outboundConns[topic][key]; ok && c == conn {
			delete(outboundConns[topic], key)
		}
	} else {
		deleted = closeAndRemovePeerTopicLocked(topic, key)
	}
	PeersMutex.Unlock()
	if conn != nil {
		conn.Close()
		stopSender(conn)
	}
	return deleted
}

// dropStaleOutboundStream closes conn, an outbound stream read under key
// after key stopped being its peer's (Task 9 deferred (1)): its
// registrations are removed by pointer, so whatever another node holds
// under key stays, and its sender is stopped. Nobody is charged. Caller
// holds no lock.
func dropStaleOutboundStream(topic [2]byte, key [4]byte, conn net.Conn) {
	PeersMutex.Lock()
	CloseAndRemoveConnection(conn)
	if c, ok := outboundConns[topic][key]; ok && c == conn {
		delete(outboundConns[topic], key)
	}
	PeersMutex.Unlock()
	conn.Close()
	stopSender(conn)
}

// registerDialedOutbound registers a freshly dialed and authenticated
// outbound stream of peerID under key: always as the topic's outbound read
// stream, and as its send path when none is registered (an accepted
// connection already there keeps sending; the other node reads from the
// outbound end of that connection). stored says whether conn is the send
// path. registered is false, and nothing changes, when key is a handle no
// longer assigned to peerID (R8, M-2). Caller holds no lock.
func registerDialedOutbound(topic [2]byte, key, ip [4]byte, peerID common.Address, conn net.Conn) (stored, registered bool) {
	PeersMutex.Lock()
	defer PeersMutex.Unlock()
	if handleNotOwnedBy(key, peerID) || bannedForTopic(topic, ip) {
		// Banned since the dial began (S2): nothing of a banned source is
		// registered. Judged under PeersMutex, which the ban takes to close
		// what is registered, so no stream slips between the two.
		return false, false
	}
	if _, ok := tcpConnections[topic]; !ok {
		tcpConnections[topic] = make(map[[4]byte]net.Conn)
	}
	if _, exists := tcpConnections[topic][key]; !exists {
		tcpConnections[topic][key] = conn
		stored = true
	}
	var topicipBytes [6]byte
	copy(topicipBytes[:], append(topic[:], key[:]...))
	peersConnected[topicipBytes] = topic
	validPeersConnected[ip] = common.ConnectionMaxTries
	nodePeersConnected[ip] = common.ConnectionMaxTries
	if _, ok := outboundConns[topic]; !ok {
		outboundConns[topic] = make(map[[4]byte]net.Conn)
	}
	outboundConns[topic][key] = conn
	return stored, true
}

// bannedForTopic reports whether transport address ip is banned for a link
// on topic. The self-nonce link is never judged by a ban (ruling R20).
func bannedForTopic(topic [2]byte, ip [4]byte) bool {
	return topic != SelfNonceTopic && IsIPBanned(ip)
}

// registerRedialedOutbound moves the registration of an outbound stream that
// was re-dialed (oldConn under oldKey) to the fresh stream newConn under
// newKey - the key of whichever node answered the re-dial - and returns
// whether newConn is now the send path under newKey. Every connection it
// takes out of a send slot - oldConn itself, or an entry it overwrites - has
// its sender stopped (NETWORK-03): those connections are not closed here.
// registered is false, and nothing changes, when newKey is a handle no
// longer assigned to newPeer (R8, M-2). Entries under oldKey are removed
// only when they are oldConn itself: oldKey may be a handle evicted - its
// connections closed, which is what made this loop re-dial - and handed to
// another node since, whose registration is not ours to touch (I-1).
// Caller holds no lock.
func registerRedialedOutbound(topic [2]byte, oldKey, newKey [4]byte, newPeer common.Address, oldConn, newConn net.Conn, storedInMap bool) (stored, registered bool) {
	PeersMutex.Lock()
	defer PeersMutex.Unlock()
	if handleNotOwnedBy(newKey, newPeer) || bannedForTopic(topic, canonicalIP(newKey)) {
		return storedInMap, false
	}
	stopSender(oldConn)
	if _, ok := tcpConnections[topic]; !ok {
		tcpConnections[topic] = make(map[[4]byte]net.Conn)
	}
	if newKey != oldKey {
		// A different node answered this transport address
		// (NAT remap); move the registration to its identity.
		if c, ok := tcpConnections[topic][oldKey]; ok && c == oldConn {
			delete(tcpConnections[topic], oldKey)
			var oldTopicIP [6]byte
			copy(oldTopicIP[:], append(topic[:], oldKey[:]...))
			delete(peersConnected, oldTopicIP)
		}
		if c, ok := outboundConns[topic][oldKey]; ok && c == oldConn {
			delete(outboundConns[topic], oldKey)
		}
	}
	// Take the send-path slot whenever it is free. A recycle
	// may have emptied it since the original dial; trusting the
	// stale outboundStoredInMap=false here would leave the topic
	// with no send path at all until the peer dials us.
	if existing, exists := tcpConnections[topic][newKey]; !exists || existing == nil {
		tcpConnections[topic][newKey] = newConn
		storedInMap = true
	} else if storedInMap {
		if existing != newConn {
			stopSender(existing)
		}
		tcpConnections[topic][newKey] = newConn
	}
	var newTopicIP [6]byte
	copy(newTopicIP[:], append(topic[:], newKey[:]...))
	peersConnected[newTopicIP] = topic
	if _, ok := outboundConns[topic]; !ok {
		outboundConns[topic] = make(map[[4]byte]net.Conn)
	}
	outboundConns[topic][newKey] = newConn
	return storedInMap, true
}

func CloseAndRemoveConnection(tcpConn net.Conn) [][]byte {
	if tcpConn == nil {
		return [][]byte{}
	}

	topicipBytes := [6]byte{}
	deletedIP := [][]byte{}
	// Find and remove the connection using pointer comparison
	for topic, connections := range tcpConnections {
		for peerIP, conn := range connections {
			if conn == tcpConn {
				deletedIP = append(deletedIP, append(topic[:], peerIP[:]...))
				tcpConn.Close()
				stopSender(tcpConn)
				copy(topicipBytes[:], append(topic[:], peerIP[:]...))
				delete(tcpConnections[topic], peerIP)
				if accepted, ok := acceptedConnections[topic][peerIP]; ok && accepted == tcpConn {
					delete(acceptedConnections[topic], peerIP)
				}
				delete(peersConnected, topicipBytes)
				delete(oldPeers, topicipBytes)
				// Trust is kept per transport source while connections are keyed
				// by handle (S1-09): drop the source's entries only when no
				// connection from that source - under any handle - remains.
				src := canonicalIP(peerIP)
				hasConnection := false
				for _, conns := range tcpConnections {
					for k := range conns {
						if canonicalIP(k) == src {
							hasConnection = true
							break
						}
					}
					if hasConnection {
						break
					}
				}
				if !hasConnection {
					delete(validPeersConnected, src)
					delete(nodePeersConnected, src)
					delete(validPeersConnected, peerIP)
					delete(nodePeersConnected, peerIP)
				}
				return deletedIP
			}
		}
	}
	// Not registered (any more): it is no send path, so no sender of it may
	// stay either.
	stopSender(tcpConn)
	return deletedIP
}
