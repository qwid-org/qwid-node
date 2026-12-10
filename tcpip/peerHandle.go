package tcpip

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// Peer handles: a stable virtual [4]byte address per authenticated nodeID.
//
// Every connection map, height claim, and message tag in this codebase is
// keyed by a 4-byte address. That key used to be the transport IP, which
// collapses two nodes behind one NAT into a single peer: their accepted
// connections evict each other on the shared (topic, ip) map slot, their
// height claims overwrite each other, and the node that cannot be dialed
// back is effectively mute. A handle is allocated from the reserved
// 240.254.0.0/16 range (class E: never a real host, unlike the private
// 10.0.0.0/8 the handles used to share with LAN peers, S1-11) the first time
// a nodeID completes the handshake and is
// stable for the life of the process, so two NAT-shared nodes become two
// distinct peers everywhere - claims, quorums, connection maps - without
// changing any handler signature or wire format.
//
// The real transport IP is kept per handle for the few places that genuinely
// need it: dialing, banning, and per-source rate limiting.
//
// Handles are never shared (S1-06). The 16-bit counter used to wrap after
// 65 536 nodeIDs - cheap to mint - and hand a live handle to a new peer,
// redirecting the honest peer's bans, limits and dials to the attacker. Now a
// handle is reused only after it has been evicted; one transport address
// holds at most maxHandlesPerIP of them (its oldest is evicted first), and
// only if the whole space is in use is the globally least recently used one
// evicted.
var (
	handleMutex    sync.Mutex
	handleByNodeID = map[[common.AddressLength]byte][4]byte{}
	realIPByHandle = map[[4]byte][4]byte{}
	nodeIDByHandle = map[[4]byte]common.Address{}
	handleLastUse  = map[[4]byte]int64{}
	handlesByIP    = map[[4]byte]map[[4]byte]struct{}{}
	handleUseClock int64
	nextHandle     uint16 = 1
	// closingHandles holds the handles evicted whose connections are still
	// being closed (X-1, ruling R8), with the transport address they had: such
	// a handle is never handed out again until its connections are gone, and
	// canonicalIP still maps it to its source meanwhile. An entry lives from
	// the eviction to the end of the HandleForPeer call that made it, so the
	// map holds at most two entries per HandleForPeer call in flight and
	// never more than handleSpace (a handle is either assigned or closing).
	closingHandles = map[[4]byte][4]byte{}
	// handleSpace is the number of usable handles: 240.254.0.1 - 240.254.255.254.
	handleSpace = 65534
)

// maxHandlesPerIP bounds the nodeIDs one transport address can hold handles
// for: well above the inbound connections it may keep (4 per topic, S1-04).
const maxHandlesPerIP = 32

// handlePrefix is the first two bytes of every peer handle.
var handlePrefix = [2]byte{240, 254}

// InHandleRange reports whether a 4-byte address lies in the peer-handle
// range, allocated or not. RealIPForHandle answers such an address itself
// for a handle no node holds any more: no transport IP is known for it.
func InHandleRange(ip [4]byte) bool {
	return ip[0] == handlePrefix[0] && ip[1] == handlePrefix[1]
}

// IsPeerHandle reports whether a 4-byte address is a virtual peer handle
// rather than a transport IP: in the handle range AND currently allocated, so
// no transport address is ever mistaken for one (S1-11).
func IsPeerHandle(ip [4]byte) bool {
	if ip[0] != handlePrefix[0] || ip[1] != handlePrefix[1] {
		return false
	}
	handleMutex.Lock()
	_, ok := nodeIDByHandle[ip]
	handleMutex.Unlock()
	return ok
}

// HandleForPeer returns the stable handle for an authenticated peer nodeID,
// allocating one on first sight, and records the transport IP currently behind
// it (a peer may reconnect from a different address; the latest one wins).
//
// Allocating may evict a handle - one of realIP's when it holds
// maxHandlesPerIP, or one of all when the whole space is in use; in either
// set the least recently used handle holding no connection, and only when
// every one holds a connection the least recently used of them (M-4: the
// last use is the last handshake, so age alone made long-lived honest
// handles the first victims). An evicted handle's connections on every topic are closed
// (X-1): after handleMutex is released, under PeersMutex, so the order stays
// PeersMutex -> handleMutex; until they are, the handle is in closingHandles
// and is not reused (R8). Precondition: the caller does not hold PeersMutex
// (true for connKeyFor's callers: the dial, the re-dial and the inbound
// handshake).
func HandleForPeer(nodeID common.Address, realIP [4]byte) [4]byte {
	var key [common.AddressLength]byte
	copy(key[:], nodeID.GetBytes())
	for {
		var evicted [][4]byte
		// Which handles hold a connection, read before handleMutex (order
		// PeersMutex -> handleMutex): an eviction picks an idle handle first
		// (M-4). A handle that gains a connection after this snapshot may
		// still be picked; its connection is then closed like any evicted
		// one.
		live := handlesWithConnections()
		handleMutex.Lock()
		handleUseClock++
		if h, ok := handleByNodeID[key]; ok {
			setHandleIPLocked(h, realIP)
			handleLastUse[h] = handleUseClock
			handleMutex.Unlock()
			return h
		}
		if len(handlesByIP[realIP]) >= maxHandlesPerIP {
			h := oldestHandleLocked(handlesByIP[realIP], live)
			evictHandleLocked(h)
			evicted = append(evicted, h)
		}
		h, ok := freeHandleLocked()
		if !ok && len(evicted) == 0 && len(nodeIDByHandle) > 0 {
			// The whole space is in use: evict the globally least recently
			// used handle. It is free only once its connections are closed,
			// so the allocation is retried after that.
			g := oldestHandleLocked(nodeIDByHandle, live)
			evictHandleLocked(g)
			evicted = append(evicted, g)
		}
		if ok {
			handleByNodeID[key] = h
			nodeIDByHandle[h] = nodeID
			setHandleIPLocked(h, realIP)
			handleLastUse[h] = handleUseClock
		}
		handleMutex.Unlock()
		closeEvictedHandles(evicted)
		if ok {
			logger.GetLogger().Printf("peer handle %v allocated for nodeID %x (transport %v)", h, nodeID.GetBytes()[:6], realIP)
			return h
		}
		if len(evicted) == 0 {
			// Every unassigned handle is still being closed by another
			// allocation; it is free in a moment.
			time.Sleep(time.Millisecond)
		}
	}
}

// closeEvictedHandles closes and unregisters every connection keyed by the
// evicted handles - send paths, accepted streams and outbound read streams on
// every topic - stopping their senders, then releases the handles for reuse
// (X-1). Discovery is not asked to re-dial them: a handle is no dialable
// address, and the evicted node redials by itself. Caller holds neither
// PeersMutex nor handleMutex. Closing a socket does not block (the close is
// non-blocking and stopSender only frees the queue), so it runs under
// PeersMutex like every other CloseAndRemoveConnection.
func closeEvictedHandles(hs [][4]byte) {
	if len(hs) == 0 {
		return
	}
	closeHandleConnections(hs)
	handleMutex.Lock()
	defer handleMutex.Unlock()
	for _, h := range hs {
		delete(closingHandles, h)
	}
}

// closeHandleConnections is closeEvictedHandles' part under PeersMutex.
func closeHandleConnections(hs [][4]byte) {
	PeersMutex.Lock()
	defer PeersMutex.Unlock()
	for _, h := range hs {
		for topic, conns := range tcpConnections {
			if c, ok := conns[h]; ok {
				CloseAndRemoveConnection(c)
				delete(tcpConnections[topic], h)
			}
		}
		for _, m := range []map[[2]byte]map[[4]byte]net.Conn{acceptedConnections, outboundConns} {
			for topic, conns := range m {
				if c, ok := conns[h]; ok {
					if c != nil {
						c.Close()
						stopSender(c)
					}
					delete(m[topic], h)
				}
			}
		}
		for k := range peersConnected {
			if [4]byte(k[2:]) == h {
				delete(peersConnected, k)
			}
		}
		for k := range oldPeers {
			if [4]byte(k[2:]) == h {
				delete(oldPeers, k)
			}
		}
	}
}

// handlesWithConnections returns the handle keys under which any connection
// is registered, on any topic, in any of the three maps. The caller holds
// neither PeersMutex nor handleMutex.
func handlesWithConnections() map[[4]byte]bool {
	live := map[[4]byte]bool{}
	PeersMutex.RLock()
	defer PeersMutex.RUnlock()
	for _, m := range []map[[2]byte]map[[4]byte]net.Conn{tcpConnections, acceptedConnections, outboundConns} {
		for _, conns := range m {
			for k := range conns {
				if k[0] == handlePrefix[0] && k[1] == handlePrefix[1] {
					live[k] = true
				}
			}
		}
	}
	return live
}

func setHandleIPLocked(h, realIP [4]byte) {
	if old, ok := realIPByHandle[h]; ok && old != realIP {
		delete(handlesByIP[old], h)
		if len(handlesByIP[old]) == 0 {
			delete(handlesByIP, old)
		}
	}
	realIPByHandle[h] = realIP
	if handlesByIP[realIP] == nil {
		handlesByIP[realIP] = map[[4]byte]struct{}{}
	}
	handlesByIP[realIP][h] = struct{}{}
}

// freeHandleLocked returns the next handle neither assigned nor closing.
func freeHandleLocked() ([4]byte, bool) {
	if len(nodeIDByHandle)+len(closingHandles) >= handleSpace {
		return [4]byte{}, false
	}
	for i := 0; i <= handleSpace; i++ {
		n := nextHandle
		nextHandle++
		if int(nextHandle) > handleSpace {
			nextHandle = 1
		}
		if n == 0 || int(n) > handleSpace {
			continue
		}
		h := [4]byte{handlePrefix[0], handlePrefix[1], byte(n >> 8), byte(n)}
		_, used := nodeIDByHandle[h]
		_, closing := closingHandles[h]
		if !used && !closing {
			return h, true
		}
	}
	return [4]byte{}, false
}

// oldestHandleLocked is the least recently used handle of set that holds
// no connection (live), or, when every one does, the least recently used of
// all.
func oldestHandleLocked[V any](set map[[4]byte]V, live map[[4]byte]bool) [4]byte {
	var idle, any [4]byte
	bestIdle, bestAny := int64(-1), int64(-1)
	for h := range set {
		t := handleLastUse[h]
		if bestAny < 0 || t < bestAny {
			any, bestAny = h, t
		}
		if !live[h] && (bestIdle < 0 || t < bestIdle) {
			idle, bestIdle = h, t
		}
	}
	if bestIdle >= 0 {
		return idle
	}
	return any
}

// evictHandleLocked unassigns h and records it in closingHandles with its
// transport address: its connections are closed by the HandleForPeer call
// that evicted it (closeEvictedHandles), and until then h is not reused.
func evictHandleLocked(h [4]byte) {
	id, ok := nodeIDByHandle[h]
	if !ok {
		return
	}
	var key [common.AddressLength]byte
	copy(key[:], id.GetBytes())
	delete(handleByNodeID, key)
	delete(nodeIDByHandle, h)
	delete(handleLastUse, h)
	if ip, ok := realIPByHandle[h]; ok {
		delete(handlesByIP[ip], h)
		if len(handlesByIP[ip]) == 0 {
			delete(handlesByIP, ip)
		}
	}
	closingHandles[h] = realIPByHandle[h]
	delete(realIPByHandle, h)
	logger.GetLogger().Printf("peer handle %v evicted (nodeID %x)", h, id.GetBytes()[:6])
}

// RealIPForHandle translates a handle back to the transport IP last seen
// behind it. For a non-handle address it returns the address itself.
//
// A handle evicted whose connections are still being closed maps to the
// transport address it had, so the trust and per-source bookkeeping of those
// closes lands on the right source.
func RealIPForHandle(ip [4]byte) ([4]byte, bool) {
	if ip[0] != handlePrefix[0] || ip[1] != handlePrefix[1] {
		return ip, true
	}
	handleMutex.Lock()
	defer handleMutex.Unlock()
	if _, ok := nodeIDByHandle[ip]; ok {
		real, ok := realIPByHandle[ip]
		return real, ok
	}
	if real, ok := closingHandles[ip]; ok {
		return real, true
	}
	return ip, true
}

// handleNotOwnedBy reports whether key is a handle-range address that is not
// (any longer) assigned to peerID - evicted after the handshake allocated it,
// and perhaps handed to another node since. A connection of peerID is never
// registered under such a key (R8, M-2). Callers hold PeersMutex (order
// PeersMutex -> handleMutex).
func handleNotOwnedBy(key [4]byte, peerID common.Address) bool {
	if key[0] != handlePrefix[0] || key[1] != handlePrefix[1] {
		return false
	}
	handleMutex.Lock()
	defer handleMutex.Unlock()
	owner, ok := nodeIDByHandle[key]
	return !ok || !bytes.Equal(owner.GetBytes(), peerID.GetBytes())
}

// PeerRef is a peer key remembered for later action, with the node id the
// key belonged to when it was remembered (stage 3B, design section 5 item 4):
// a handle may be evicted and handed to another node meanwhile, and what was
// meant for the first node must not close or throttle the second. A
// transport-IP key has no owner and is never stale.
type PeerRef struct {
	Key   [4]byte
	Owner common.Address
}

// RefOf captures key with the node id it belongs to NOW: the handle's owner,
// or the zero address for a transport-IP key or an unassigned handle (whose
// ref is stale from the start - nothing of its later owner is ever acted on).
func RefOf(key [4]byte) PeerRef {
	ref := PeerRef{Key: key}
	if key[0] != handlePrefix[0] || key[1] != handlePrefix[1] {
		return ref
	}
	handleMutex.Lock()
	ref.Owner = nodeIDByHandle[key]
	handleMutex.Unlock()
	return ref
}

// Stale reports whether r's key is a handle no longer assigned to the node it
// was captured for. Takes handleMutex: a caller may hold PeersMutex.
func (r PeerRef) Stale() bool {
	return handleNotOwnedBy(r.Key, r.Owner)
}

// AssignHandleForTest gives handle h to nodeID behind realIP, as an
// allocation (or an eviction and reuse) would, and returns a function that
// puts back what h held before. For tests of other packages that remember
// handles; never called by the node.
func AssignHandleForTest(h [4]byte, nodeID common.Address, realIP [4]byte) (restore func()) {
	handleMutex.Lock()
	prevOwner, hadOwner := nodeIDByHandle[h]
	prevIP, hadIP := realIPByHandle[h]
	unassignHandleLocked(h)
	assignHandleLocked(h, nodeID, realIP)
	handleMutex.Unlock()
	return func() {
		handleMutex.Lock()
		defer handleMutex.Unlock()
		unassignHandleLocked(h)
		if hadOwner {
			assignHandleLocked(h, prevOwner, prevIP)
		} else if hadIP {
			setHandleIPLocked(h, prevIP)
		}
	}
}

func unassignHandleLocked(h [4]byte) {
	if owner, ok := nodeIDByHandle[h]; ok {
		var k [common.AddressLength]byte
		copy(k[:], owner.GetBytes())
		if handleByNodeID[k] == h {
			delete(handleByNodeID, k)
		}
		delete(nodeIDByHandle, h)
	}
	if ip, ok := realIPByHandle[h]; ok {
		delete(handlesByIP[ip], h)
		if len(handlesByIP[ip]) == 0 {
			delete(handlesByIP, ip)
		}
		delete(realIPByHandle, h)
	}
	delete(handleLastUse, h)
}

func assignHandleLocked(h [4]byte, nodeID common.Address, realIP [4]byte) {
	var k [common.AddressLength]byte
	copy(k[:], nodeID.GetBytes())
	handleByNodeID[k] = h
	nodeIDByHandle[h] = nodeID
	setHandleIPLocked(h, realIP)
	handleUseClock++
	handleLastUse[h] = handleUseClock
}

// canonicalIP maps a handle to its transport IP for the subsystems that work
// per SOURCE rather than per node: dialing, bans, trust and rate limits. A
// handle with no known transport (should not happen) maps to itself, which is
// harmless - a 240.254/16 address is neither dialable nor shared.
func canonicalIP(ip [4]byte) [4]byte {
	if real, ok := RealIPForHandle(ip); ok {
		return real
	}
	return ip
}

// selfNodeID is the wallet identity handshakes present; a peer whose nodeID
// equals ours is our own self-connection and never gets a handle.
func selfNodeID() (common.Address, bool) {
	id, err := localHandshakeIdentity()
	if err != nil {
		return common.Address{}, false
	}
	return id.Address, true
}

// connKeyFor decides the map/tag key for an authenticated connection: the
// peer's handle, except for our own self-connection, which keeps the transport
// address so the established self-connection semantics (IsSelfIP, the shared
// dial/accept ends of one loopback link) stay untouched. Precondition: the
// caller does not hold PeersMutex (HandleForPeer may close evicted
// connections under it).
func connKeyFor(peerID common.Address, realIP [4]byte) [4]byte {
	if self, ok := selfNodeID(); ok && bytes.Equal(self.GetBytes(), peerID.GetBytes()) {
		return realIP
	}
	return HandleForPeer(peerID, realIP)
}

// PeerLabel renders a peer address for logs. A virtual handle becomes
// "peer-N(nodeIDprefix@transportIP)" so an operator never has to guess which
// node "[10 254 0 1]" is — handle numbering is LOCAL to each node (allocated
// in first-seen order), so the same virtual address means different peers in
// different nodes' logs. A plain transport IP renders as before.
func PeerLabel(ip [4]byte) string {
	if !IsPeerHandle(ip) {
		return fmt.Sprintf("%v", ip)
	}
	handleMutex.Lock()
	real := realIPByHandle[ip]
	id, okID := nodeIDByHandle[ip]
	handleMutex.Unlock()
	n := int(ip[2])<<8 | int(ip[3])
	if !okID {
		return fmt.Sprintf("peer-%d(?)", n)
	}
	return fmt.Sprintf("peer-%d(%x@%d.%d.%d.%d)", n, id.GetBytes()[:4], real[0], real[1], real[2], real[3])
}

// Topic handlers: the services' OnMessage entry points, registered so the
// accepted-connection receive loops (which live in tcpip and cannot import the
// services) can dispatch inbound messages.
var (
	topicHandlerMutex sync.RWMutex
	topicHandlers     = map[[2]byte]func([4]byte, []byte){}
)

// RegisterTopicHandler installs the message handler for a topic. Called once
// per topic by the owning service at startup, alongside StartNewListener.
func RegisterTopicHandler(topic [2]byte, handler func(addr [4]byte, m []byte)) {
	topicHandlerMutex.Lock()
	topicHandlers[topic] = handler
	topicHandlerMutex.Unlock()
}

func topicHandler(topic [2]byte) func([4]byte, []byte) {
	topicHandlerMutex.RLock()
	defer topicHandlerMutex.RUnlock()
	return topicHandlers[topic]
}

// Wire framing: MessageInitialization || uint32 big-endian body length || body,
// back to back on the stream.
//
// Frames are delimited by their length, never by a marker searched in the
// data (S1-01). Bodies are raw binary carrying sender-chosen bytes - OptData,
// contract code - so the old "<-END->" delimiter could be planted inside a
// transaction: every node relaying it had its messages cut in two and was
// penalised for the "violation", while the author went unpunished.
const frameHeaderLen = 8

func encodeFrame(body []byte) []byte {
	f := make([]byte, frameHeaderLen, frameHeaderLen+len(body))
	copy(f, common.MessageInitialization[:])
	binary.BigEndian.PutUint32(f[4:], uint32(len(body)))
	return append(f, body...)
}

// frameAssembler reassembles frames for one connection. Frames split across
// reads and several frames in one read are both handled.
type frameAssembler struct {
	topic [2]byte
	buf   []byte
	// skip counts body bytes of an over-long frame still to be dropped: they
	// are counted off, never buffered, so a declared length cannot make us
	// allocate.
	skip int64
	// broken is set by a wrong initialization marker. A length-framed stream
	// cannot be resynchronised after that, so all further input is dropped and
	// reported until the connection goes away.
	broken bool
	// skipSize is the declared length of the over-long frame being skipped.
	skipSize int64
	// started is when the frame in progress began (NETWORK-05); zero while
	// no frame is partially received. boundary records that a push consumed
	// a frame end, so the bytes left over belong to a new frame.
	started  time.Time
	boundary bool
	// winStart, winCur and winPrev count the bytes received in the current
	// and the previous partialWindow (the partial-frame budget's victim
	// choice, NETWORK-05).
	winStart        time.Time
	winCur, winPrev int64
}

// partialWindow is the window of frameAssembler's byte counters; a partial
// frame younger than it is never closed for the budget.
const partialWindow = 10 * time.Second

// noteBytes counts n bytes received at now.
func (fa *frameAssembler) noteBytes(n int, now time.Time) {
	if fa.winStart.IsZero() {
		fa.winStart = now
	}
	if d := now.Sub(fa.winStart); d >= partialWindow {
		k := d / partialWindow
		fa.winPrev = 0
		if k == 1 {
			fa.winPrev = fa.winCur
		}
		fa.winCur = 0
		fa.winStart = fa.winStart.Add(k * partialWindow)
	}
	fa.winCur += int64(n)
}

// lastFullWindow is what the counters say was received in the last full
// window before now.
func lastFullWindow(winStart time.Time, cur, prev int64, now time.Time) int64 {
	switch d := now.Sub(winStart); {
	case d < partialWindow:
		return prev
	case d < 2*partialWindow:
		return cur
	default:
		return 0
	}
}

// Partial-frame budget (NETWORK-05, fix plan 06). Per topic, the buffers of
// the partial frames accepted connections hold - those above smallFrameBytes
// - sum to at most topicByteBudget(topic), the send side's budget (8 frame
// caps). After a read or a timeout of an accepted loop finds its topic above
// it, the connection whose partial frame started more than partialWindow ago
// and received the fewest bytes in the last full window is closed, as an
// overdue frame is (no penalty), until the topic is within the budget or no
// such frame is left. A frame younger than partialWindow is never closed, so
// memory exceeds the budget at most by what such frames received in their
// first window. Outbound links (at most MaxPeersConnected) are not counted.
type partialHolder struct {
	key             [4]byte
	buffered        int64 // the partial frame's buffer when above smallFrameBytes, else 0
	started         time.Time
	winStart        time.Time
	winCur, winPrev int64
	closed          bool
	close           func()
}

var partialFrames = struct {
	sync.Mutex
	holders map[[2]byte]map[*partialHolder]struct{}
	sum     map[[2]byte]int64
}{holders: map[[2]byte]map[*partialHolder]struct{}{}, sum: map[[2]byte]int64{}}

// notePartial records fa's partial frame for h and reports whether the
// budget closed h meanwhile.
func notePartial(topic [2]byte, h *partialHolder, fa *frameAssembler) (closed bool) {
	var buffered int64
	if fa.inFrame() && cap(fa.buf) > smallFrameBytes {
		buffered = int64(cap(fa.buf))
	}
	partialFrames.Lock()
	defer partialFrames.Unlock()
	if h.closed {
		return true
	}
	if partialFrames.holders[topic] == nil {
		partialFrames.holders[topic] = map[*partialHolder]struct{}{}
	}
	partialFrames.holders[topic][h] = struct{}{}
	partialFrames.sum[topic] += buffered - h.buffered
	h.buffered, h.started = buffered, fa.started
	h.winStart, h.winCur, h.winPrev = fa.winStart, fa.winCur, fa.winPrev
	return false
}

// releasePartial takes h out of the budget (its loop returned).
func releasePartial(topic [2]byte, h *partialHolder) {
	partialFrames.Lock()
	defer partialFrames.Unlock()
	if _, ok := partialFrames.holders[topic][h]; ok {
		delete(partialFrames.holders[topic], h)
		partialFrames.sum[topic] -= h.buffered
	}
	h.buffered, h.closed = 0, true
}

// enforcePartialBudget closes the slowest old partial frames of topic until
// it is within its budget, and reports whether it closed self.
func enforcePartialBudget(topic [2]byte, self *partialHolder, now time.Time) (closedSelf bool) {
	type victim struct {
		h       *partialHolder
		last    int64
		started time.Time
		sum     int64
	}
	var victims []victim
	partialFrames.Lock()
	for partialFrames.sum[topic] > topicByteBudget(topic) {
		var pick *partialHolder
		var pickLast int64
		for h := range partialFrames.holders[topic] {
			if h.buffered == 0 || h.started.IsZero() || now.Sub(h.started) <= partialWindow {
				continue
			}
			last := lastFullWindow(h.winStart, h.winCur, h.winPrev, now)
			if pick == nil || last < pickLast || (last == pickLast && h.started.Before(pick.started)) {
				pick, pickLast = h, last
			}
		}
		if pick == nil {
			break
		}
		victims = append(victims, victim{pick, pickLast, pick.started, partialFrames.sum[topic]})
		delete(partialFrames.holders[topic], pick)
		partialFrames.sum[topic] -= pick.buffered
		pick.buffered, pick.closed = 0, true
	}
	partialFrames.Unlock()
	for _, v := range victims {
		logger.GetLogger().Printf("partial frames on topic %c%c buffer %d bytes, above the budget %d - closing %s (frame started %v ago, %d bytes in the last %v)",
			topic[0], topic[1], v.sum, topicByteBudget(topic), PeerLabel(v.h.key), now.Sub(v.started).Truncate(time.Second), v.last, partialWindow)
		v.h.close()
		closedSelf = closedSelf || v.h == self
	}
	return closedSelf
}

// Partial-frame deadline (NETWORK-05). A frame an accepted connection has
// STARTED - header seen and body incomplete, or header incomplete after its
// first byte - must complete within frameDeadline of its start, or the
// connection is closed (no penalty). An idle connection is never closed by
// it: an accepted link that never sends is our send leg to that peer.
//
// The honest sender bounds every frame by its own overall write deadline,
// 4 s + encoded bytes / 64 KiB s (writeEncodedFrame), and writes the frame
// in one go, header and first body bytes in one record. A write returns when
// the bytes are in the sender's kernel, so up to its socket send buffer may
// still be on the way when its deadline passes: partialFrameSlack covers a
// 4 MiB buffer (Linux's default tcp_wmem maximum) drained at the 64 KiB/s the
// sender's deadline assumes. Our clock starts no earlier than the sender's
// first write (bytes cannot arrive before they are sent) and after our own
// handling of the read that carried them (noteClock), so an honest sender
// within its bound is never cut.
//
// The slack is at least partialFrameSlack and at least half the sender's
// deadline (M-5): the sender guarantees only an average rate into its kernel
// over its deadline D, so a buffer B behind a frame of L bytes may take up to
// B*D/(L-B) to drain - about 87 s for 4 MiB behind 16 MiB.
const (
	// partialFrameSlack: 4 MiB at 64 KiB/s, the slack's floor.
	partialFrameSlack = 64 * time.Second
	// partialHeaderDeadline: an honest peer never splits a header (it comes
	// whole in the frame's first record).
	partialHeaderDeadline = 4 * time.Second
)

// frameDeadline is how long a frame of the declared body size may take from
// its first byte; known is false while its header is incomplete.
func frameDeadline(size int64, known bool) time.Duration {
	if !known {
		return partialHeaderDeadline
	}
	encoded := size + frameHeaderLen
	sender := frameWriteDeadline(int(encoded))
	return sender + max(partialFrameSlack, sender/2)
}

// FrameDeliveryBound is the longest an honest peer may take to deliver a
// frame of bodyBytes from its first byte: the sender's size-based deadline
// plus the receiver's slack (frameDeadline). Request/answer bookkeeping above
// the transport (the sync header-request TTL) waits at least this long.
func FrameDeliveryBound(bodyBytes int64) time.Duration {
	return frameDeadline(bodyBytes, true)
}

// inFrame reports whether a frame is partially received.
func (fa *frameAssembler) inFrame() bool {
	return !fa.broken && (len(fa.buf) > 0 || fa.skip > 0)
}

// declaredSize is the body length of the frame in progress, if its header
// is complete.
func (fa *frameAssembler) declaredSize() (int64, bool) {
	if fa.skip > 0 {
		return fa.skipSize, true
	}
	if len(fa.buf) >= frameHeaderLen {
		return int64(binary.BigEndian.Uint32(fa.buf[4:frameHeaderLen])), true
	}
	return 0, false
}

// noteClock runs after a read's messages were handled: it starts the clock
// of a frame that began in that read (at now, so our own handling time is
// never counted against the peer) and clears it when no frame is partial.
func (fa *frameAssembler) noteClock(now time.Time) {
	switch {
	case !fa.inFrame():
		fa.started = time.Time{}
	case fa.started.IsZero() || fa.boundary:
		fa.started = now
	}
	fa.boundary = false
}

// dueBy is when the frame in progress must be complete.
func (fa *frameAssembler) dueBy() (time.Time, bool) {
	if !fa.inFrame() || fa.started.IsZero() {
		return time.Time{}, false
	}
	size, known := fa.declaredSize()
	// An over-long frame (skipped, never buffered) gets the deadline of the
	// largest frame the topic accepts, not one sized by its declared length
	// of up to 4 GiB (M-6).
	size = min(size, int64(MaxMessageSizeForTopic(fa.topic)))
	return fa.started.Add(frameDeadline(size, known)), true
}

// overdue reports whether a frame has started and now is past its deadline.
func (fa *frameAssembler) overdue(now time.Time) bool {
	due, ok := fa.dueBy()
	return ok && now.After(due)
}

// push consumes one read chunk and returns every complete message payload,
// plus whether a protocol violation was seen (over-long or empty frame, bad
// initialization marker, or input on a broken stream).
func (fa *frameAssembler) push(r []byte) (payloads [][]byte, violation bool) {
	if fa.broken {
		return nil, true
	}
	if fa.skip > 0 {
		n := min(fa.skip, int64(len(r)))
		fa.skip -= n
		r = r[n:]
		if fa.skip == 0 {
			fa.boundary = true
		}
	}
	fa.buf = append(fa.buf, r...)
	// off is how far into fa.buf complete frames have been taken. The buffer
	// is compacted once, after the loop, and only if something was taken:
	// copying everything buffered on every read made a frame of n bytes cost
	// n*n/32KB of copying - 18 GB for a 16 MB frame arriving in 16 KB records
	// (audit 2026-11-12 F-NET-01). Payloads are copies, so they stay valid
	// while the buffer is reused.
	off := 0
	for len(fa.buf)-off >= frameHeaderLen {
		head := fa.buf[off:]
		if !bytes.Equal(head[:4], common.MessageInitialization[:]) {
			logger.GetLogger().Println("wrong MessageInitialization", head[:4], "should be", common.MessageInitialization[:])
			fa.broken = true
			fa.buf = nil
			return payloads, true
		}
		size := int64(binary.BigEndian.Uint32(head[4:frameHeaderLen]))
		if size > int64(MaxMessageSizeForTopic(fa.topic)) {
			logger.GetLogger().Printf("error: too long message received on topic %c%c: %d bytes, cap is %d",
				fa.topic[0], fa.topic[1], size, MaxMessageSizeForTopic(fa.topic))
			violation = true
			rest := head[frameHeaderLen:]
			n := min(size, int64(len(rest)))
			fa.skip = size - n
			fa.skipSize = size
			off += frameHeaderLen + int(n)
			continue
		}
		if size == 0 {
			violation = true
			off += frameHeaderLen
			continue
		}
		if int64(len(head)) < frameHeaderLen+size {
			break
		}
		end := frameHeaderLen + int(size)
		payloads = append(payloads, append([]byte(nil), head[frameHeaderLen:end]...))
		off += end
	}
	if off > 0 {
		fa.boundary = true
		rest := fa.buf[off:]
		if len(rest) == 0 {
			fa.buf = nil // do not pin a large buffer behind an idle connection
		} else if cap(fa.buf) > 64<<10 {
			fa.buf = bytes.Clone(rest)
		} else {
			fa.buf = append(fa.buf[:0], rest...)
		}
	}
	return payloads, violation
}

// acceptedReceiveLoop reads an ACCEPTED (inbound) connection and dispatches
// its messages, tagged with the peer's handle.
//
// Accepted connections used to be write-only: each side read only the links it
// dialed itself. Between two publicly-routable nodes that works (two
// unidirectional links), but a peer behind NAT cannot be dialed back - its
// only link is the one it dialed to us, it sends on that link, and nothing on
// our side ever read it, so the peer was mute. This loop closes that gap.
//
// Silence here is LEGITIMATE and never fatal: for a publicly-routable peer the
// accepted link is our send-leg (the peer reads it and writes nothing), so a
// quiet-death timeout would tear down our own send path. The loop exits only
// when the connection actually errors or closes; TCP keepalive plus LoopSend
// write errors handle genuinely dead sockets. The one exception is a frame
// the peer STARTED and did not complete within frameDeadline (NETWORK-05):
// the connection is closed, without a penalty.
func acceptedReceiveLoop(topic [2]byte, key [4]byte, realIP [4]byte, peerID common.Address, conn net.Conn) {
	handler := topicHandler(topic)
	fa := frameAssembler{topic: topic}
	// closeConn closes the connection, also when it was no send path; the
	// partial-frame budget calls it from another connection's loop.
	closeConn := func() {
		PeersMutex.Lock()
		CloseAndRemoveConnection(conn)
		if stored, ok := acceptedConnections[topic][key]; ok && stored == conn {
			delete(acceptedConnections[topic], key)
		}
		PeersMutex.Unlock()
		conn.Close()
		stopSender(conn)
	}
	partial := &partialHolder{key: key, close: closeConn}
	defer releasePartial(topic, partial)
	// closeOverdue closes the connection whose partial frame missed its
	// deadline and reports whether it did.
	closeOverdue := func() bool {
		if !fa.overdue(frameNow()) {
			return false
		}
		size, known := fa.declaredSize()
		logger.GetLogger().Printf("%s on topic %c%c left a frame incomplete past its deadline (declared %d bytes, header complete %v) - connection closed",
			PeerLabel(key), topic[0], topic[1], size, known)
		closeConn()
		return true
	}
	// overBudget runs the partial-frame budget after a read or a timeout and
	// reports whether it closed this connection.
	overBudget := func() bool {
		return notePartial(topic, partial, &fa) || enforcePartialBudget(topic, partial, frameNow())
	}
	// lastNote throttles the shared inbound-activity record to ~1/s; this loop
	// sees one call per KB fragment. Recorded under KEY (the handle), because
	// that is the address the missing-tx watchdog knows the peer by — and this
	// loop is the ONLY path a NAT peer's bx answers arrive on, so without this
	// the watchdog is blind to their in-flight transfers and recycles them.
	lastNote := time.Time{}
	for {
		select {
		case <-Quit:
			return
		default:
		}
		// Wake up for the partial frame's deadline, not only every idle wait,
		// and at least once a window while it counts against the budget.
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
		if r == nil {
			if closeOverdue() || overBudget() {
				return
			}
			continue
		}
		if handleNotOwnedBy(key, peerID) {
			// key was evicted (R8): its connections are being closed and the
			// handle may belong to another node already, so nothing read
			// here is dispatched under it.
			PeersMutex.Lock()
			CloseAndRemoveConnection(conn)
			PeersMutex.Unlock()
			conn.Close()
			stopSender(conn)
			return
		}
		if time.Since(lastNote) >= time.Second {
			NoteInbound(topic, key)
			lastNote = time.Now()
		}
		if bytes.Equal(r, []byte("<-CLS->")) || bytes.Equal(r, []byte("<-ERR->")) || bytes.Equal(r, []byte("<-BAD->")) {
			// The peer closed or the stream broke; unregister whatever is still
			// stored under this key so LoopSend stops targeting a dead socket.
			PeersMutex.Lock()
			if stored, ok := acceptedConnections[topic][key]; ok && stored == conn {
				CloseAndRemoveConnection(conn)
			}
			PeersMutex.Unlock()
			if bytes.Equal(r, []byte("<-BAD->")) {
				// KEYS-06: a record failed authentication - the stream is
				// broken for good. Close it also when another connection is
				// stored under the key. Nobody is charged.
				logger.GetLogger().Printf("record from %s on topic %c%c failed authentication - connection closed",
					PeerLabel(key), topic[0], topic[1])
				conn.Close()
			}
			stopSender(conn) // a broken stream is no send path either
			return
		}
		fa.noteBytes(len(r), frameNow())
		payloads, violation := fa.push(r)
		if violation {
			PeersMutex.Lock()
			ban := ReduceTrustRegisterPeer(realIP)
			PeersMutex.Unlock()
			if ban {
				BanIP(realIP)
				conn.Close()
				stopSender(conn)
				return
			}
			// The valid frames of the same read are still dispatched, as the
			// outbound loop does (F-NET-03).
		}
		for _, m := range payloads {
			var head [2]byte
			if len(m) >= 2 {
				copy(head[:], m[:2])
			}
			// Rate limiting stays per transport source - that is what the
			// limiter defends against - while dispatch is tagged per node.
			if allowed, penalise := CheckMessageRate(realIP, head); !allowed {
				// Excess past the first in this window is dropped quietly.
				if !penalise {
					continue
				}
				logger.GetLogger().Printf("message rate limit exceeded for %v (head %q)", realIP, string(head[:]))
				PeersMutex.Lock()
				ban := ReduceTrustRegisterPeer(realIP)
				PeersMutex.Unlock()
				if ban {
					BanIP(realIP)
					conn.Close()
					stopSender(conn)
					return
				}
				continue
			}
			if handler != nil {
				handler(key, m)
			}
		}
		fa.noteClock(frameNow())
		if closeOverdue() || overBudget() {
			return
		}
	}
}

// Clock and idle read wait of the accepted receive loop; variables for tests.
var (
	frameNow             = time.Now
	acceptedIdleReadWait = 30 * time.Second
)
