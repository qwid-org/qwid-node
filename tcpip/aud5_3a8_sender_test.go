package tcpip

import (
	"bytes"
	"io"
	"net"
	"runtime"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
)

// AUD5-3A-8 (audit 2026-12-05 NETWORK-03, design section 7): one bounded
// queue and one sender per connection. LoopSend used to write every target
// itself, so one peer that stopped reading held up the topic for everybody.

// waitFor polls cond until it holds or timeout passes.
func waitFor(timeout time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// registerSendConn installs conn as the send path under key on topic, its
// source trusted, as an authenticated connection is.
func registerSendConn(t *testing.T, topic [2]byte, key [4]byte, conn net.Conn) {
	t.Helper()
	PeersMutex.Lock()
	tcpConnections[topic][key] = conn
	validPeersConnected[key] = common.ConnectionMaxTries
	PeersMutex.Unlock()
	t.Cleanup(func() {
		PeersMutex.Lock()
		if c, ok := tcpConnections[topic][key]; ok && c == conn {
			delete(tcpConnections[topic], key)
		}
		if c, ok := acceptedConnections[topic][key]; ok && c == conn {
			delete(acceptedConnections[topic], key)
		}
		delete(validPeersConnected, key)
		PeersMutex.Unlock()
		conn.Close()
		stopSender(conn)
	})
}

// isolateSenders gives the test its own ChanPeer (failed writes notify it)
// and, at the end, waits until every sender the test started has gone
// before restoring it. It returns the sender count at the start.
func isolateSenders(t *testing.T) int {
	t.Helper()
	saved := ChanPeer
	ChanPeer = make(chan []byte, 4096)
	t.Cleanup(func() { ChanPeer = saved })
	base := SenderCountForTest()
	t.Cleanup(func() { settleSenders(t, base) })
	return base
}

// stalledPeer registers a connection whose peer never reads.
func stalledPeer(t *testing.T, topic [2]byte, key [4]byte) (local, remote net.Conn) {
	t.Helper()
	local, remote = net.Pipe()
	t.Cleanup(func() { remote.Close() })
	registerSendConn(t, topic, key, local)
	return local, remote
}

// readingPeer registers a connection whose peer reads every frame and hands
// each payload to the returned channel.
func readingPeer(t *testing.T, topic [2]byte, key [4]byte) (local net.Conn, got <-chan []byte) {
	t.Helper()
	local, remote := net.Pipe()
	ch := make(chan []byte, 1024)
	go func() {
		fa := frameAssembler{topic: topic}
		buf := make([]byte, 64*1024)
		for {
			n, err := remote.Read(buf)
			if err != nil {
				return
			}
			payloads, _ := fa.push(buf[:n])
			for _, p := range payloads {
				select {
				case ch <- p:
				default:
				}
			}
		}
	}()
	t.Cleanup(func() { remote.Close() })
	registerSendConn(t, topic, key, local)
	return local, ch
}

func senderOf(conn net.Conn) (frames int, bytes int64, ok bool) {
	senderMutex.Lock()
	defer senderMutex.Unlock()
	s := senders[conn]
	if s == nil {
		return 0, 0, false
	}
	return s.frames, s.bytes, true
}

func senderRunning(conn net.Conn) bool {
	senderMutex.Lock()
	defer senderMutex.Unlock()
	s := senders[conn]
	return s != nil && s.running
}

// senderWriting: conn's sender runs and has taken its only frame off the
// queue - its write is in flight (or about to start, past the stop check).
func senderWriting(conn net.Conn) bool {
	senderMutex.Lock()
	defer senderMutex.Unlock()
	s := senders[conn]
	return s != nil && s.running && len(s.queue) == 0 && s.frames > 0
}

func broadcastMsg(body []byte) []byte {
	return append([]byte{0, 0, 0, 0}, body...)
}

func unicastMsg(key [4]byte, body []byte) []byte {
	return append(append([]byte{}, key[:]...), body...)
}

// settleSenders waits until every sender a test left has gone and reports
// whether it did.
func settleSenders(t *testing.T, base int) {
	t.Helper()
	if !waitFor(5*time.Second, func() bool { return SenderCountForTest() <= base }) {
		t.Fatalf("senders left: %d, want %d", SenderCountForTest(), base)
	}
}

func TestStalledPeerDoesNotDelayOthers(t *testing.T) {
	topic := TransactionTopic
	isolateSenders(t)
	keyA := [4]byte{10, 88, 1, 1}
	keyB := [4]byte{10, 88, 1, 2}
	keyC := [4]byte{10, 88, 1, 3}
	stalled, stalledRemote := stalledPeer(t, topic, keyA)
	_, gotB := readingPeer(t, topic, keyB)
	_, gotC := readingPeer(t, topic, keyC)

	// Three broadcasts, sent one after another as LoopSend sends them, reach
	// both reading peers within a second each, while the first frame to the
	// stalled peer sits in its write (4 s deadline).
	bodies := [][]byte{}
	for i := 0; i < 3; i++ {
		bodies = append(bodies, []byte{'t', 'x', byte(i), 1, 2, 3})
	}
	go func() {
		for _, b := range bodies {
			dispatch(topic, broadcastMsg(b))
		}
	}()
	for i, body := range bodies {
		for _, got := range []<-chan []byte{gotB, gotC} {
			select {
			case p := <-got:
				if !bytes.Equal(p, body) {
					t.Fatalf("broadcast %d arrived as %x", i, p)
				}
			case <-time.After(time.Second):
				t.Fatalf("broadcast %d did not reach a reading peer within 1 s: the stalled peer delays the others", i)
			}
		}
	}
	if !waitFor(time.Second, func() bool { f, _, _ := senderOf(stalled); return f == 3 }) {
		t.Fatal("the stalled peer's queue does not hold the three broadcasts")
	}

	// The stalled queue stops at its bound; the rest is dropped for it alone.
	droppedBefore := droppedFrames.Load()
	for i := 0; i < 100; i++ {
		dispatch(topic, broadcastMsg([]byte{'t', 'x', 9, byte(i)}))
	}
	frames, queued, ok := senderOf(stalled)
	if !ok {
		t.Fatal("no queue for the stalled connection")
	}
	if frames != senderQueueFrames {
		t.Fatalf("stalled queue holds %d frames, want its bound %d", frames, senderQueueFrames)
	}
	if queued > connByteBound(topic) {
		t.Fatalf("stalled queue holds %d bytes, above one frame cap %d", queued, connByteBound(topic))
	}
	if d := droppedFrames.Load() - droppedBefore; d < int64(103-senderQueueFrames) {
		t.Fatalf("%d frame(s) counted dropped, want at least %d", d, 103-senderQueueFrames)
	}

	// At the write deadline (4 s for a small frame) the stalled connection is
	// closed and unregistered, and its queue freed.
	if !waitFor(7*time.Second, func() bool {
		PeersMutex.RLock()
		_, still := tcpConnections[topic][keyA]
		PeersMutex.RUnlock()
		_, _, has := senderOf(stalled)
		return !still && !has
	}) {
		t.Fatal("the stalled connection was not closed and freed after its write deadline")
	}
	_ = stalledRemote.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := stalledRemote.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("the stalled peer's end reads %v, want EOF (connection closed)", err)
	}
}

// setWriteStallTimeout shortens writeStallTimeout for one test. Call it
// before isolateSenders, so it is restored after the test's senders are gone.
func setWriteStallTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	saved := writeStallTimeout
	writeStallTimeout = d
	t.Cleanup(func() { writeStallTimeout = saved })
}

func topicQueued(topic [2]byte) int64 {
	senderMutex.Lock()
	defer senderMutex.Unlock()
	return topicQueuedBytes[topic]
}

func registered(topic [2]byte, key [4]byte) bool {
	PeersMutex.RLock()
	defer PeersMutex.RUnlock()
	_, ok := tcpConnections[topic][key]
	return ok
}

// TestTopicBudgetWith70StalledConnections: 70 peers that never read pin the
// sync topic's byte budget. The budget holds; small frames still flow (to a
// healthy peer, and into a stalled peer's queue up to its frame bound); and
// once the stalled writes make no progress for writeStallTimeout the stalled
// connections are closed and the budget is free again (ruling R18).
func TestTopicBudgetWith70StalledConnections(t *testing.T) {
	// The budget must be full before the first stalled write ends, also on a slow
	// machine under the race detector. Below writeRateGrace, so that this timeout,
	// not the minimum rate, closes the connections.
	stall := 9 * time.Second
	setWriteStallTimeout(t, stall)
	isolateSenders(t)
	topic := SyncTopic
	if topicByteBudget(topic) != topicFrameBudget*(int64(common.MaxMsgSizeSync)+frameHeaderLen) {
		t.Fatalf("sync topic budget %d", topicByteBudget(topic))
	}
	const n = 70
	keys := make([][4]byte, n)
	conns := make([]net.Conn, n)
	for i := range keys {
		keys[i] = [4]byte{10, 88, 2, byte(i + 1)}
		conns[i], _ = stalledPeer(t, topic, keys[i])
	}
	body := bytes.Repeat([]byte{'s'}, 1<<20)
	// The budget: 8 frames of the sync cap with their headers, 128 MiB + 64 B.
	check := func(step string) {
		t.Helper()
		if q := topicQueued(topic); q > topicByteBudget(topic) {
			t.Fatalf("%s: %d distinct bytes queued on the topic, above %d", step, q, topicByteBudget(topic))
		}
	}

	// A broadcast frame is encoded once and shared by every queue.
	f := dispatch(topic, broadcastMsg(body))
	if f == nil || f.refs.Load() != n {
		refs := int32(-1)
		if f != nil {
			refs = f.refs.Load()
		}
		t.Fatalf("broadcast frame refs %d, want one shared frame for %d targets", refs, n)
	}
	if q := topicQueued(topic); q != int64(len(f.b)) {
		t.Fatalf("a frame shared by %d queues counts %d bytes, want once (%d)", n, q, len(f.b))
	}

	// Distinct unicast frames to every stalled peer until they are dropped:
	// the topic never holds more than its budget.
	frameLen := int64(len(body) + frameHeaderLen)
	accepted := 0
	for round := 0; round < 3; round++ {
		for i := range keys {
			before := droppedFrames.Load()
			dispatch(topic, unicastMsg(keys[i], body))
			if droppedFrames.Load() == before {
				accepted++
			}
			check("unicast")
		}
	}
	if want := int(topicByteBudget(topic)/frameLen) - 1; accepted != want {
		t.Fatalf("%d distinct frames accepted after the broadcast, want %d (the budget)", accepted, want)
	}

	// Fill the budget to the last byte with one more distinct frame.
	rest := topicByteBudget(topic) - topicQueued(topic)
	if rest <= smallFrameBytes {
		t.Fatalf("budget remainder %d", rest)
	}
	before0 := droppedFrames.Load()
	dispatch(topic, unicastMsg(keys[n-1], make([]byte, rest-frameHeaderLen)))
	if droppedFrames.Load() != before0 || topicQueued(topic) != topicByteBudget(topic) {
		t.Fatalf("the budget is not full: %d of %d", topicQueued(topic), topicByteBudget(topic))
	}

	// The budget is pinned: a large distinct frame for a healthy peer is
	// refused...
	healthyKey := [4]byte{10, 88, 2, 200}
	_, healthy := readingPeer(t, topic, healthyKey)
	before := droppedFrames.Load()
	dispatch(topic, unicastMsg(healthyKey, body))
	if droppedFrames.Load() != before+1 {
		t.Fatal("a large frame was accepted while the budget is pinned")
	}
	// ...(i) but small frames are not dropped for bytes: to the healthy
	// peer they are delivered, unicast and broadcast alike,
	small := bytes.Repeat([]byte{'h'}, smallFrameBytes-frameHeaderLen)
	for _, msg := range [][]byte{unicastMsg(healthyKey, small), broadcastMsg(small)} {
		dispatch(topic, msg)
		select {
		case p := <-healthy:
			if !bytes.Equal(p, small) {
				t.Fatalf("small frame arrived as %d bytes", len(p))
			}
		case <-time.After(time.Second):
			t.Fatal("a small frame did not reach the healthy peer while the budget is pinned")
		}
	}
	// and a stalled peer's queue takes them up to its frame bound.
	queuedFrames, _, _ := senderOf(conns[0])
	took := 0
	for i := 0; i < senderQueueFrames+5; i++ {
		before := droppedFrames.Load()
		dispatch(topic, unicastMsg(keys[0], small))
		if droppedFrames.Load() == before {
			took++
		}
	}
	if took != senderQueueFrames-queuedFrames {
		t.Fatalf("a stalled queue holding %d frames took %d small frames, want %d (its frame bound)", queuedFrames, took, senderQueueFrames-queuedFrames)
	}
	if frames, _, _ := senderOf(conns[0]); frames != senderQueueFrames {
		t.Fatalf("stalled queue holds %d frames, want %d", frames, senderQueueFrames)
	}
	check("small frames")

	// (ii) No slice of the stalled writes completes within writeStallTimeout:
	// each stalled connection is closed, its sender stopped, the budget free.
	if !waitFor(stall+4*time.Second, func() bool {
		for _, k := range keys {
			if registered(topic, k) {
				return false
			}
		}
		for _, c := range conns {
			if _, _, ok := senderOf(c); ok {
				return false
			}
		}
		return topicQueued(topic) == 0
	}) {
		t.Fatalf("stalled connections not closed and freed after the stall timeout (queued %d bytes)", topicQueued(topic))
	}
	if !registered(topic, healthyKey) {
		t.Fatal("the healthy peer was closed")
	}
	// A new large distinct frame is accepted and delivered again.
	before = droppedFrames.Load()
	dispatch(topic, unicastMsg(healthyKey, body))
	if droppedFrames.Load() != before {
		t.Fatal("a large frame is still refused after the budget was released")
	}
	select {
	case p := <-healthy:
		if !bytes.Equal(p, body) {
			t.Fatalf("large frame arrived as %d bytes", len(p))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the large frame did not reach the healthy peer")
	}
}

// TestSenderStopsOnEveryReplacementPath (Review Focus 4): whichever way a
// connection stops being a send path, its sender stops and its queue goes.
func TestSenderStopsOnEveryReplacementPath(t *testing.T) {
	isolateSenders(t)
	topic := SyncTopic
	key := [4]byte{10, 88, 3, 1}
	frame := []byte{'h', 'i', 1, 2, 3}

	// stalledWith starts a sender blocked in its write on a stalled
	// connection registered under key.
	stalledWith := func(t *testing.T) (net.Conn, net.Conn) {
		local, remote := stalledPeer(t, topic, key)
		dispatch(topic, unicastMsg(key, frame))
		// Wait for the write itself, not only for running: enqueue sets
		// running before the goroutine starts, and a stopSender landing
		// before the goroutine takes the frame lets it finish at once and
		// drop the record - a later enqueue then makes a new one.
		if !waitFor(time.Second, func() bool { return senderWriting(local) }) {
			t.Fatal("no sender blocked in its write")
		}
		return local, remote
	}
	// idleWith leaves an idle, registered queue record for a reading
	// connection registered under k.
	idleWith := func(t *testing.T, k [4]byte) net.Conn {
		local, got := readingPeer(t, topic, k)
		dispatch(topic, unicastMsg(k, frame))
		select {
		case <-got:
		case <-time.After(time.Second):
			t.Fatal("frame not delivered")
		}
		if !waitFor(time.Second, func() bool { _, _, ok := senderOf(local); return ok && !senderRunning(local) }) {
			t.Fatal("no idle queue record")
		}
		return local
	}

	paths := []struct {
		name    string
		idleToo bool
		run     func(t *testing.T, conn, remote net.Conn)
	}{
		{"write failure", false, func(t *testing.T, conn, remote net.Conn) { remote.Close() }},
		{"CloseAndRemoveConnection", true, func(t *testing.T, conn, _ net.Conn) {
			PeersMutex.Lock()
			CloseAndRemoveConnection(conn)
			PeersMutex.Unlock()
		}},
		{"closeAndRemovePeerTopic", true, func(t *testing.T, conn, _ net.Conn) {
			PeersMutex.Lock()
			acceptedConnections[topic][key] = conn
			PeersMutex.Unlock()
			closeAndRemovePeerTopic(topic, key)
		}},
		{"BanIP", true, func(t *testing.T, conn, _ net.Conn) {
			t.Cleanup(func() {
				bannedIPMutex.Lock()
				delete(bannedIP, key)
				bannedIPMutex.Unlock()
			})
			BanIP(key)
		}},
		{"publishAcceptedConn replaces an accepted conn", true, func(t *testing.T, conn, _ net.Conn) {
			PeersMutex.Lock()
			acceptedConnections[topic][key] = conn
			PeersMutex.Unlock()
			fresh, freshRemote := net.Pipe()
			t.Cleanup(func() { fresh.Close(); freshRemote.Close() })
			publishAcceptedConn(topic, key, common.Address{}, fresh)
			t.Cleanup(func() {
				PeersMutex.Lock()
				delete(tcpConnections[topic], key)
				delete(acceptedConnections[topic], key)
				PeersMutex.Unlock()
			})
		}},
		{"outbound re-dial (old stream closed, then re-registered)", true, func(t *testing.T, conn, _ net.Conn) {
			// As StartNewConnection does: close the broken stream, stop its
			// sender, then register the re-dialed one under the new key.
			conn.Close()
			stopSender(conn)
			fresh, freshRemote := net.Pipe()
			t.Cleanup(func() { fresh.Close(); freshRemote.Close() })
			newKey := [4]byte{10, 88, 3, 2}
			registerRedialedOutbound(topic, key, newKey, common.Address{}, conn, fresh, true)
			t.Cleanup(func() {
				PeersMutex.Lock()
				delete(tcpConnections[topic], newKey)
				delete(outboundConns[topic], newKey)
				var tk [6]byte
				copy(tk[:2], topic[:])
				copy(tk[2:], newKey[:])
				delete(peersConnected, tk)
				PeersMutex.Unlock()
			})
		}},
		{"listener shutdown", true, func(t *testing.T, conn, _ net.Conn) { closeTopicConnections(topic) }},
	}
	// Each path is run twice: with a sender blocked in its write on a stalled
	// peer (the goroutine must end), and with an idle queue record of a
	// reading peer (the record must go - no write fails to clean it up).
	for _, p := range paths {
		for _, idle := range []bool{false, true} {
			if idle && !p.idleToo {
				continue
			}
			name := p.name + map[bool]string{false: " (sender writing)", true: " (idle record)"}[idle]
			t.Run(name, func(t *testing.T) {
				base := SenderCountForTest()
				runtime.GC()
				goBase := runtime.NumGoroutine()
				var conn, remote net.Conn
				if idle {
					conn = idleWith(t, key)
				} else {
					conn, remote = stalledWith(t)
				}
				if SenderCountForTest() != base+1 {
					t.Fatalf("senders %d, want %d", SenderCountForTest(), base+1)
				}
				p.run(t, conn, remote)
				if !waitFor(2*time.Second, func() bool {
					return SenderCountForTest() == base && runtime.NumGoroutine() <= goBase
				}) {
					t.Fatalf("after %s: %d sender(s) (want %d), %d goroutines (baseline %d)",
						name, SenderCountForTest(), base, runtime.NumGoroutine(), goBase)
				}
			})
		}
	}

	// Paths that take a connection out of its send slot WITHOUT closing it:
	// the queue record must go by itself.
	t.Run("publishAcceptedConn replaces an outbound stream", func(t *testing.T) {
		base := SenderCountForTest()
		out := idleWith(t, key)
		fresh, freshRemote := net.Pipe()
		t.Cleanup(func() { fresh.Close(); freshRemote.Close() })
		publishAcceptedConn(topic, key, common.Address{}, fresh)
		t.Cleanup(func() {
			PeersMutex.Lock()
			delete(acceptedConnections[topic], key)
			PeersMutex.Unlock()
		})
		if SenderCountForTest() != base {
			t.Fatalf("the replaced outbound stream kept its queue (%d senders, want %d)", SenderCountForTest(), base)
		}
		assertPipeWorksFrom(t, out) // its receive side is untouched
	})
	t.Run("outbound re-dial rekeys and overwrites", func(t *testing.T) {
		base := SenderCountForTest()
		old := idleWith(t, key)
		otherKey := [4]byte{10, 88, 3, 3}
		holder := idleWith(t, otherKey)
		if SenderCountForTest() != base+2 {
			t.Fatalf("senders %d, want %d", SenderCountForTest(), base+2)
		}
		fresh, freshRemote := net.Pipe()
		t.Cleanup(func() { fresh.Close(); freshRemote.Close() })
		registerRedialedOutbound(topic, key, otherKey, common.Address{}, old, fresh, true)
		t.Cleanup(func() {
			PeersMutex.Lock()
			delete(tcpConnections[topic], otherKey)
			delete(outboundConns[topic], otherKey)
			PeersMutex.Unlock()
		})
		if SenderCountForTest() != base {
			t.Fatalf("re-dial left %d sender(s), want %d (old %v, overwritten %v)", SenderCountForTest(), base,
				func() bool { _, _, ok := senderOf(old); return ok }(), func() bool { _, _, ok := senderOf(holder); return ok }())
		}
	})
	t.Run("Quit stops the topic's senders", func(t *testing.T) {
		base := SenderCountForTest()
		idleWith(t, key)
		stopTopicSenders(topic)
		if SenderCountForTest() != base {
			t.Fatalf("senders %d after stopTopicSenders, want %d", SenderCountForTest(), base)
		}
	})
	t.Run("backstop: unregistered without stopSender", func(t *testing.T) {
		// A connection that leaves the maps on a path that does not stop its
		// sender (handle eviction before X-1) frees its record at the next
		// idle point of its sender.
		base := SenderCountForTest()
		local, got := readingPeer(t, topic, key)
		PeersMutex.Lock()
		delete(tcpConnections[topic], key)
		PeersMutex.Unlock()
		enqueue(topic, key, local, newSharedFrame(frame))
		select {
		case <-got:
		case <-time.After(time.Second):
			t.Fatal("frame not delivered")
		}
		if !waitFor(2*time.Second, func() bool { return SenderCountForTest() == base }) {
			t.Fatalf("an unregistered connection kept its queue record (%d senders, want %d)", SenderCountForTest(), base)
		}
	})
	t.Run("backstop: a dropped frame for an unregistered conn leaves nothing", func(t *testing.T) {
		base := SenderCountForTest()
		local, remote := net.Pipe()
		t.Cleanup(func() { local.Close(); remote.Close() })
		oversized := make([]byte, connByteBound(topic)) // with its header, above one frame cap
		if enqueue(topic, key, local, newSharedFrame(oversized)) {
			t.Fatal("a frame above the connection's byte bound was queued")
		}
		if SenderCountForTest() != base {
			t.Fatalf("a refused frame for an unregistered connection left a record (%d senders, want %d)", SenderCountForTest(), base)
		}
	})
	t.Run("stopped sender takes no frames", func(t *testing.T) {
		base := SenderCountForTest()
		conn, _ := stalledWith(t)
		stopSender(conn)
		if enqueue(topic, key, conn, newSharedFrame(frame)) {
			t.Fatal("a frame was queued on a stopped sender")
		}
		conn.Close()
		if !waitFor(2*time.Second, func() bool { return SenderCountForTest() == base }) {
			t.Fatalf("senders %d, want %d", SenderCountForTest(), base)
		}
	})
}

// assertPipeWorksFrom checks that conn still carries a write to its reading
// peer (readingPeer's goroutine consumes it).
func assertPipeWorksFrom(t *testing.T, conn net.Conn) {
	t.Helper()
	_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
	if _, err := conn.Write(encodeFrame([]byte("ok"))); err != nil {
		t.Fatalf("the connection was closed: %v", err)
	}
}

// Per connection, frames leave in the order they were queued and never
// interleave: the reader sees exactly the payloads, in order.
func TestSenderKeepsPerConnectionOrder(t *testing.T) {
	topic := NonceTopic
	isolateSenders(t)
	key := [4]byte{10, 88, 4, 1}
	_, got := readingPeer(t, topic, key)
	for i := 0; i < 40; i++ {
		dispatch(topic, unicastMsg(key, bytes.Repeat([]byte{byte(i)}, 1000+i)))
	}
	for i := 0; i < 40; i++ {
		select {
		case p := <-got:
			if !bytes.Equal(p, bytes.Repeat([]byte{byte(i)}, 1000+i)) {
				t.Fatalf("frame %d arrived out of order or garbled (len %d, first %d)", i, len(p), p[0])
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("frame %d never arrived", i)
		}
	}
}

// QueueCongested reads the requester's own queue; a key with no send path
// is "congested" (an answer could not leave).
func TestQueueCongestedReadsTheRequestersQueue(t *testing.T) {
	topic := TransactionTopic
	isolateSenders(t)
	slow := [4]byte{10, 88, 5, 1}
	fast := [4]byte{10, 88, 5, 2}
	stalledPeer(t, topic, slow)
	readingPeer(t, topic, fast)
	if QueueCongested(topic, slow) || QueueCongested(topic, fast) {
		t.Fatal("an empty queue reads congested")
	}
	if n := QueueFramesForTest(topic, slow, senderQueueFrames/2+1, []byte("bx")); n != senderQueueFrames/2+1 {
		t.Fatalf("queued %d", n)
	}
	if !QueueCongested(topic, slow) {
		t.Fatal("a queue above half its frame bound does not read congested")
	}
	if QueueCongested(topic, fast) {
		t.Fatal("another peer's queue reads congested")
	}
	if !QueueCongested(topic, [4]byte{10, 88, 5, 9}) {
		t.Fatal("a requester with no send path does not read congested")
	}
}
