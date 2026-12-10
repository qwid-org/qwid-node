package tcpip

import (
	"errors"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qwid-org/qwid-node/logger"
)

// Per-connection sending (audit 2026-12-05 NETWORK-03, stage 3A design
// section 7).
//
// LoopSend used to write every message to every target itself, one after the
// other, with a write deadline that grows with the message (4 s + 1 s per
// 64 KiB, minutes for a 12 MB answer). One peer that stopped reading held up
// everything the node sent on that topic to everybody else - blocks, nonces,
// sync answers - for the whole deadline. Now LoopSend only picks the targets
// and enqueues; each CONNECTION OBJECT has its own bounded queue and its own
// sender goroutine, so a stalled peer delays nobody but itself.
//
// Senders are keyed by the net.Conn object, never by the map key: a
// connection is re-keyed (outbound re-dial to another node id) or replaced
// under its key (an accepted stream, an outbound stream taking a free slot)
// without being closed, and two goroutines writing one connection would
// interleave frames and break the encrypted transport's record counter.
//
// Bounds (every one checked at enqueue, never by waiting):
//   - per connection: at most senderQueueFrames frames and at most one frame
//     of the topic (connByteBound) queued, the frame being written included;
//   - per topic: at most topicFrameBudget frames of the topic
//     (topicByteBudget) of DISTINCT frames queued over all connections - a
//     broadcast frame is encoded once and shared by every queue it sits in,
//     and counts once;
//   - small frames (at most smallFrameBytes encoded: hi, header requests,
//     nonces, small gossip) are held to the frame bound only (ruling R18):
//     never counted against nor refused by the byte bounds, so peers that pin
//     the topic budget with large answers they never read cannot stop them.
//     They still wait in FIFO order behind the frame in flight. Worst case
//     this adds per topic: connections x senderQueueFrames x smallFrameBytes,
//     70 x 64 x 16 KiB = 70 MiB (64 inbound + 6 outbound connections).
//
// A peer that stops or trickles is detected below the encryption (stallConn):
// every raw write of a frame - in production a 4-byte record header or one
// record of at most 16 KiB + 16 bytes, since maxRecordPayload is 16 KiB -
// must complete within writeStallTimeout, which alone only guarantees one
// record per 10 s (about 1.6 KiB/s). So, once writeRateGrace has passed since
// the frame's first write, the frame must also have written at least
// rate x elapsed bytes (ruling R19), else the write fails with
// errWriteTooSlow; the rate is the average that finishes the frame by its
// size-based deadline (frameWriteDeadline), at least writeMinRate
// (R3-NETWORK-05: a peer reading a 16 MiB frame at 16 KiB/s held its cap of
// the topic budget for the whole 260 s deadline, and the write failed
// anyway). Either failure closes the connection as on any failed write.
//
// A frame that does not fit is dropped for that peer only, counted, and
// logged at most once a minute per connection. The sender goroutine runs only
// while its queue holds frames; the queue record lives while the connection
// is registered and is freed by stopSender on every path that drops the
// connection (and, as a backstop, when its sender finds the connection no
// longer registered).
const (
	// senderQueueFrames bounds the frames queued for one connection.
	senderQueueFrames = 64
	// topicFrameBudget bounds, per topic, the distinct frames queued over all
	// connections, in frame caps of the topic: 8 x 16 MB = 128 MB on the sync
	// and transaction topics.
	topicFrameBudget = 8
	// smallFrameBytes: a frame of at most this many encoded bytes bypasses
	// both byte bounds (ruling R18).
	smallFrameBytes = 16 << 10
	// stallConn's own slices are at most writeSliceBytes (a variable, for
	// tests); the encrypted connection's raw writes are always shorter.
)

// Write-progress limits below the encryption (rulings R18, R19); variables
// for tests.
var (
	// writeSliceBytes: stallConn cuts a write into slices of at most this.
	writeSliceBytes = 64 << 10
	// writeStallTimeout: every raw write (slice) must complete within it.
	// With 16 KiB records this alone is a floor of one record per 10 s,
	// about 1.6 KiB/s.
	writeStallTimeout = 10 * time.Second
	// writeRateGrace: how long a frame may write before writeMinRate applies.
	writeRateGrace = 10 * time.Second
	// writeMinRate (bytes per second): from writeRateGrace on, a frame must
	// have written at least writeMinRate x elapsed bytes. 16 KiB/s is a
	// quarter of the 64 KiB/s the size-based deadline assumes for mobile
	// uplinks.
	writeMinRate int64 = 16 << 10
)

// frameWriteDeadline is the overall write deadline of a frame of n encoded
// bytes: 4 s plus 1 s per 64 KiB (the 64 KiB/s a mobile uplink gives).
func frameWriteDeadline(n int) time.Duration {
	return 4*time.Second + time.Duration(n/(64*1024))*time.Second
}

// frameMinRate is the average rate (bytes per second) a frame of n encoded
// bytes must keep from writeRateGrace on: the one that finishes it by
// frameWriteDeadline(n), at least writeMinRate - about 63 KiB/s for a
// 12-16 MiB frame, 51 KiB/s for 1 MiB, writeMinRate up to about 76 KiB.
func frameMinRate(n int) int64 {
	return max(writeMinRate, int64(float64(n)/frameWriteDeadline(n).Seconds()))
}

// errWriteTooSlow: a frame fell below its rate after writeRateGrace.
var errWriteTooSlow = errors.New("write too slow: below the minimum send rate")

// stallConn sits under the encrypted connection (newEncryptedConn wraps the
// raw stream), so it sees ciphertext: records, their boundaries and their
// counter are untouched, and the byte stream is the same as one unsliced
// write. It cuts a write into slices of at most writeSliceBytes and gives
// each the earliest of: writeStallTimeout from now, the frame's overall
// deadline and, for the rate check, the moment the frame would fall below
// its rate if this slice wrote nothing. The per-frame state is reset by
// beginFrame, which writeEncodedFrame calls once per frame, or by
// SetWriteDeadline (rate writeMinRate).
type stallConn struct {
	net.Conn
	mu    sync.Mutex
	total time.Time // the overall write deadline; zero: none
	start time.Time // the frame's first raw write; zero: none yet
	sent  int64     // bytes the frame has written
	rate  int64     // the frame's rate (frameMinRate); 0: writeMinRate
}

// stallNow is the clock of stallConn (a variable for tests).
var stallNow = time.Now

// beginFrame starts a frame of n encoded bytes: its overall deadline
// frameWriteDeadline(n) from now and its rate frameMinRate(n).
func (c *stallConn) beginFrame(n int) error {
	c.mu.Lock()
	c.total, c.start, c.sent, c.rate = stallNow().Add(frameWriteDeadline(n)), time.Time{}, 0, frameMinRate(n)
	t := c.total
	c.mu.Unlock()
	return c.Conn.SetWriteDeadline(t)
}

// SetWriteDeadline records the overall deadline of a new frame of unknown
// length (rate writeMinRate) and sets it below.
func (c *stallConn) SetWriteDeadline(t time.Time) error {
	c.mu.Lock()
	c.total, c.start, c.sent, c.rate = t, time.Time{}, 0, 0
	c.mu.Unlock()
	return c.Conn.SetWriteDeadline(t)
}

// SetDeadline is SetWriteDeadline plus the read deadline.
func (c *stallConn) SetDeadline(t time.Time) error {
	c.mu.Lock()
	c.total, c.start, c.sent, c.rate = t, time.Time{}, 0, 0
	c.mu.Unlock()
	return c.Conn.SetDeadline(t)
}

// rateDeadlineLocked is when the frame falls below its rate if nothing
// more is written: max(start + grace, start + sent/rate).
func (c *stallConn) rateDeadlineLocked() time.Time {
	rate := c.rate
	if rate <= 0 {
		rate = writeMinRate
	}
	behind := c.start.Add(time.Duration(float64(c.sent) / float64(rate) * float64(time.Second)))
	if grace := c.start.Add(writeRateGrace); grace.After(behind) {
		return grace
	}
	return behind
}

func (c *stallConn) Write(p []byte) (int, error) {
	written := 0
	for len(p) > 0 {
		slice := p
		if len(slice) > writeSliceBytes {
			slice = slice[:writeSliceBytes]
		}
		c.mu.Lock()
		now := stallNow()
		if c.start.IsZero() {
			c.start = now
		}
		rateDL := c.rateDeadlineLocked()
		if !now.Before(rateDL) {
			sent, elapsed := c.sent, now.Sub(c.start)
			c.mu.Unlock()
			return written, fmt.Errorf("%w: %d bytes in %v", errWriteTooSlow, sent, elapsed.Truncate(time.Millisecond))
		}
		dl, byRate := now.Add(writeStallTimeout), false
		if !c.total.IsZero() && c.total.Before(dl) {
			dl = c.total
		}
		if rateDL.Before(dl) {
			dl, byRate = rateDL, true
		}
		c.mu.Unlock()
		if err := c.Conn.SetWriteDeadline(dl); err != nil {
			return written, err
		}
		n, err := c.Conn.Write(slice)
		written += n
		c.mu.Lock()
		c.sent += int64(n)
		sent, elapsed := c.sent, stallNow().Sub(c.start)
		c.mu.Unlock()
		if err != nil {
			var ne net.Error
			if byRate && errors.As(err, &ne) && ne.Timeout() {
				return written, fmt.Errorf("%w: %d bytes in %v", errWriteTooSlow, sent, elapsed.Truncate(time.Millisecond))
			}
			return written, err
		}
		p = p[n:]
	}
	return written, nil
}

// connByteBound is what one connection may hold queued on topic: one frame of
// the topic's cap (the body cap plus the frame header, so a body at the cap
// the receiver accepts still fits).
func connByteBound(topic [2]byte) int64 {
	return int64(MaxMessageSizeForTopic(topic)) + frameHeaderLen
}

// topicByteBudget is what all connections of topic may hold queued together,
// counting a frame shared by several queues once.
func topicByteBudget(topic [2]byte) int64 {
	return topicFrameBudget * connByteBound(topic)
}

// sharedFrame is one encoded frame, shared by every queue it was enqueued
// in. refs counts the queues holding it (the frame being written included);
// it is changed only under senderMutex, and the frame leaves its topic's
// budget when the last reference goes.
type sharedFrame struct {
	b    []byte
	refs atomic.Int32
}

// counted is what f counts against the byte bounds: nothing for a small
// frame (at most smallFrameBytes encoded), its encoded length otherwise.
func (f *sharedFrame) counted() int64 {
	if len(f.b) <= smallFrameBytes {
		return 0
	}
	return int64(len(f.b))
}

// newSharedFrame encodes body once (the wire format of encodeFrame).
func newSharedFrame(body []byte) *sharedFrame {
	return &sharedFrame{b: encodeFrame(body)}
}

// connSender is the queue of one connection.
type connSender struct {
	conn  net.Conn
	topic [2]byte
	key   [4]byte // the key of the last enqueue, for logs only
	queue []*sharedFrame
	// frames and bytes count the queue AND the frame being written.
	frames  int
	bytes   int64
	running bool // a sender goroutine owns the connection's writes
	stopped bool // stopSender ran; nothing is enqueued any more
	// drop accounting for the once-a-minute line.
	dropped     int
	lastDropLog time.Time
}

var (
	// senderMutex guards senders, topicQueuedBytes, every connSender and
	// every sharedFrame's refs. Lock order: PeersMutex -> handleMutex ->
	// senderMutex; nothing is taken while senderMutex is held and no I/O
	// runs under it.
	senderMutex      sync.Mutex
	senders          = map[net.Conn]*connSender{}
	topicQueuedBytes = map[[2]byte]int64{}
	// droppedFrames counts every frame dropped for a peer (full queue,
	// topic budget, stopped sender) since start.
	droppedFrames atomic.Int64
)

// enqueue queues f for the connection conn, registered under key on topic,
// and starts its sender if none runs. It never blocks on the peer. False: the
// frame was dropped for this peer (counted, logged at most once a minute per
// connection).
func enqueue(topic [2]byte, key [4]byte, conn net.Conn, f *sharedFrame) bool {
	senderMutex.Lock()
	s := senders[conn]
	if s == nil {
		s = &connSender{conn: conn, topic: topic}
		senders[conn] = s
	}
	s.key = key
	if s.stopped {
		senderMutex.Unlock()
		droppedFrames.Add(1)
		return false
	}
	// A small frame is held to the frame bound only (ruling R18): it never
	// counts against, and is never refused by, the byte bounds.
	c := f.counted()
	fits := s.frames < senderQueueFrames
	if fits && c > 0 {
		fits = s.bytes+c <= connByteBound(topic) &&
			(f.refs.Load() > 0 || topicQueuedBytes[topic]+c <= topicByteBudget(topic))
	}
	if !fits {
		s.dropped++
		logNow := time.Since(s.lastDropLog) >= time.Minute
		dropped := s.dropped
		if logNow {
			s.dropped = 0
			s.lastDropLog = time.Now()
		}
		idle := !s.running && s.frames == 0
		senderMutex.Unlock()
		droppedFrames.Add(1)
		if logNow {
			logger.GetLogger().Printf("send queue to %s full - dropped %d frame(s) in the last minute", PeerLabel(key), dropped)
		}
		if idle {
			// No sender runs to reach its idle check: keep the record only
			// while the connection is registered (a connection dropped
			// between LoopSend's snapshot and here leaves nothing behind).
			s.finish(false)
		}
		return false
	}
	if f.refs.Add(1) == 1 && c > 0 {
		topicQueuedBytes[topic] += c
	}
	s.queue = append(s.queue, f)
	s.frames++
	s.bytes += c
	if !s.running {
		s.running = true
		go s.run()
	}
	senderMutex.Unlock()
	return true
}

// releaseFrameLocked drops one reference to f; the last one takes the frame
// out of its topic's budget. Caller holds senderMutex.
func releaseFrameLocked(topic [2]byte, f *sharedFrame) {
	if f.refs.Add(-1) == 0 && f.counted() > 0 {
		topicQueuedBytes[topic] -= f.counted()
		if topicQueuedBytes[topic] <= 0 {
			delete(topicQueuedBytes, topic)
		}
	}
}

// run writes the queue FIFO, one frame at a time, and returns when the queue
// is empty or the sender was stopped. Only one run exists per connSender
// (running), so writes to one connection never overlap.
func (s *connSender) run() {
	for {
		senderMutex.Lock()
		if s.stopped || len(s.queue) == 0 {
			s.running = false
			stopped := s.stopped
			senderMutex.Unlock()
			s.finish(stopped)
			return
		}
		f := s.queue[0]
		s.queue[0] = nil
		s.queue = s.queue[1:]
		key := s.key
		senderMutex.Unlock()

		err := writeEncodedFrame(s.conn, f.b)

		senderMutex.Lock()
		s.frames--
		s.bytes -= f.counted()
		releaseFrameLocked(s.topic, f)
		senderMutex.Unlock()

		if err != nil {
			logger.GetLogger().Printf("send to %s on topic %c%c failed: %v", PeerLabel(key), s.topic[0], s.topic[1], err)
			// As LoopSend did on a failed write: close and unregister the
			// connection and ask discovery to re-establish what was deleted.
			PeersMutex.Lock()
			deleted := CloseAndRemoveConnection(s.conn)
			PeersMutex.Unlock()
			stopSender(s.conn) // also when the connection was no longer registered
			for _, d := range deleted {
				select {
				case ChanPeer <- d:
				default:
					logger.GetLogger().Println("NP-M2: ChanPeer full, dropping peer notification")
				}
			}
		}
	}
}

// finish runs when the sender goroutine leaves: a stopped sender's record is
// removed now that no write is in flight; an idle one is kept while its
// connection is registered for sending and removed otherwise (a backstop for
// a path that dropped the connection without stopSender).
func (s *connSender) finish(stopped bool) {
	registered := false
	if !stopped {
		PeersMutex.RLock()
		for _, c := range tcpConnections[s.topic] {
			if c == s.conn {
				registered = true
				break
			}
		}
		PeersMutex.RUnlock()
	}
	senderMutex.Lock()
	defer senderMutex.Unlock()
	if senders[s.conn] != s || s.running {
		return // a new enqueue restarted it, or the record was replaced
	}
	if s.stopped || (!registered && len(s.queue) == 0) {
		delete(senders, s.conn)
	}
}

// stopSender stops the sender of conn and frees its queue. Idempotent. A
// write in flight finishes (closing the connection ends it at once; otherwise
// its deadline does) and the record goes when it does; no frame is enqueued
// for conn after this.
func stopSender(conn net.Conn) {
	if conn == nil {
		return
	}
	senderMutex.Lock()
	defer senderMutex.Unlock()
	s := senders[conn]
	if s == nil {
		return
	}
	s.stopped = true
	for i, f := range s.queue {
		s.frames--
		s.bytes -= f.counted()
		releaseFrameLocked(s.topic, f)
		s.queue[i] = nil
	}
	s.queue = nil
	if !s.running {
		delete(senders, conn)
	}
}

// stopTopicSenders stops every sender of topic (LoopSend leaving on Quit).
func stopTopicSenders(topic [2]byte) {
	senderMutex.Lock()
	conns := []net.Conn{}
	for c, s := range senders {
		if s.topic == topic {
			conns = append(conns, c)
		}
	}
	senderMutex.Unlock()
	for _, c := range conns {
		stopSender(c)
	}
}

// QueueCongested reports whether the connection registered under key on
// topic - the one a unicast answer to key would be queued on - holds more
// than half of its frame bound or of its byte bound. A key with no send path
// (no connection, or a source LoopSend would not send to) also answers true:
// an answer built for it would be dropped at once, so building it is work for
// nothing.
func QueueCongested(topic [2]byte, key [4]byte) bool {
	PeersMutex.RLock()
	defer PeersMutex.RUnlock()
	conn, ok := unicastTargetLocked(topic, key)
	if !ok {
		return true
	}
	senderMutex.Lock()
	defer senderMutex.Unlock()
	s := senders[conn]
	if s == nil {
		return false
	}
	return s.frames > senderQueueFrames/2 || s.bytes > connByteBound(topic)/2
}

// EnqueueUnicast queues msg for the one peer under key on topic, now, on the
// caller's goroutine, and reports whether the frame entered that peer's queue
// (stage 3B design section 5 item 7): the target is the one LoopSend's
// dispatch picks for a unicast (unicastTargetLocked, snapshotted under
// PeersMutex.RLock and released before queueing) and the bounds are
// enqueue's - the frame bound, the connection's and the topic's byte bounds,
// the small-frame bypass. False: no trusted connection under key, a full
// queue or topic budget, or a stopped sender. It writes nothing itself; the
// connection's sender goroutine does. For a caller that must know whether
// it asked (header requests); every other sender keeps the asynchronous
// channel.
func EnqueueUnicast(topic [2]byte, key [4]byte, msg []byte) bool {
	PeersMutex.RLock()
	conn, ok := unicastTargetLocked(topic, key)
	PeersMutex.RUnlock()
	if !ok {
		return false
	}
	return enqueue(topic, key, conn, newSharedFrame(msg))
}

// unicastTargetLocked is LoopSend's unicast addressing: the connection under
// key, if its transport source is trusted. Caller holds PeersMutex.
func unicastTargetLocked(topic [2]byte, key [4]byte) (net.Conn, bool) {
	if _, ok := validPeersConnected[canonicalIP(key)]; !ok {
		return nil, false
	}
	conn, ok := tcpConnections[topic][key]
	return conn, ok && conn != nil
}

// SenderCountForTest returns how many connection queues are registered.
func SenderCountForTest() int {
	senderMutex.Lock()
	defer senderMutex.Unlock()
	return len(senders)
}

// ConnectForTest registers conn as the send path under key on topic, its
// source trusted and listed among the topic's peers (GetPeersConnected), as
// an authenticated connection would be; remove closes and unregisters it.
// For tests of other packages that read send queues.
func ConnectForTest(topic [2]byte, key [4]byte, conn net.Conn) (remove func()) {
	PeersMutex.Lock()
	if tcpConnections[topic] == nil {
		tcpConnections[topic] = map[[4]byte]net.Conn{}
	}
	tcpConnections[topic][key] = conn
	var topicKey [6]byte
	copy(topicKey[:], append(topic[:], key[:]...))
	peersConnected[topicKey] = topic
	validPeersConnected[canonicalIP(key)] = 3
	PeersMutex.Unlock()
	return func() {
		PeersMutex.Lock()
		CloseAndRemoveConnection(conn)
		PeersMutex.Unlock()
	}
}

// QueueFramesForTest enqueues n frames of body, each its own frame, on the
// send path under key on topic, as LoopSend would for n unicast messages;
// it returns how many were queued.
func QueueFramesForTest(topic [2]byte, key [4]byte, n int, body []byte) int {
	PeersMutex.RLock()
	conn, ok := unicastTargetLocked(topic, key)
	PeersMutex.RUnlock()
	queued := 0
	for i := 0; ok && i < n; i++ {
		if enqueue(topic, key, conn, newSharedFrame(body)) {
			queued++
		}
	}
	return queued
}
