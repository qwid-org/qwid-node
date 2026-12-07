package tcpip

import (
	"bytes"
	"errors"
	"net"
	"testing"
	"time"
)

// AUD5-3A-8 fix round 2 (ruling R19): with 16 KiB records the per-write
// stall timeout alone lets a peer take one record per 10 s; a frame must
// also keep writeMinRate once writeRateGrace has passed. These tests run on
// the ENCRYPTED path (newEncryptedConn over a pipe), where every raw write is
// one record header or one record.

// setRateLimits scales the write-progress limits for one test; call it
// before isolateSenders.
func setRateLimits(t *testing.T, stall, grace time.Duration, rate int64) {
	t.Helper()
	savedStall, savedGrace, savedRate := writeStallTimeout, writeRateGrace, writeMinRate
	writeStallTimeout, writeRateGrace, writeMinRate = stall, grace, rate
	t.Cleanup(func() { writeStallTimeout, writeRateGrace, writeMinRate = savedStall, savedGrace, savedRate })
}

// recordWireBytes is one full record on the wire: header, payload, tag.
const recordWireBytes = 4 + maxRecordPayload + 16

// throttledEncryptedPeer returns our encrypted end of a link whose peer takes
// one raw write (a record header or a record) every interval, so one record
// per two intervals, and a channel with the
// frames the peer decrypts. The relay stops (and closes the peer's side) when
// our end goes away.
func throttledEncryptedPeer(t *testing.T, topic [2]byte, interval time.Duration) (net.Conn, <-chan []byte) {
	return throttledEncryptedPeerN(t, topic, interval, 0)
}

// throttledEncryptedPeerN is throttledEncryptedPeer whose peer stops reading
// (without closing) after limit raw writes; 0: never.
func throttledEncryptedPeerN(t *testing.T, topic [2]byte, interval time.Duration, limit int) (net.Conn, <-chan []byte) {
	t.Helper()
	ours, wire := net.Pipe()
	relayIn, relayOut := net.Pipe()
	peer, err := newEncryptedConn(relayOut, testKeys(t))
	if err != nil {
		t.Fatal(err)
	}
	ec, err := newEncryptedConn(ours, testKeys(t))
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		defer relayIn.Close()
		buf := make([]byte, recordWireBytes)
		for reads := 0; limit == 0 || reads < limit; reads++ {
			// One raw write per interval: a record's header or its
			// ciphertext (net.Pipe hands over at most one write per Read).
			time.Sleep(interval)
			n, err := wire.Read(buf)
			if n > 0 {
				if _, werr := relayIn.Write(buf[:n]); werr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	got := make(chan []byte, 16)
	go func() {
		fa := frameAssembler{topic: topic}
		buf := make([]byte, 64<<10)
		for {
			n, err := peer.Read(buf)
			if err != nil {
				return
			}
			ps, _ := fa.push(buf[:n])
			for _, p := range ps {
				got <- p
			}
		}
	}()
	t.Cleanup(func() { ec.Close(); wire.Close(); relayOut.Close() })
	return ec, got
}

// TestTricklerCutAfterGrace: a peer taking one record per 100 ms (~160 KiB/s,
// far above the stall timeout's floor) but below the scaled minimum rate of
// 1 MiB/s is cut shortly after the 500 ms grace with errWriteTooSlow - not at
// the frame's size-based deadline (20 s for 1 MiB) - and, through the
// sender, its connection is closed and its queue and budget released.
func TestTricklerCutAfterGrace(t *testing.T) {
	grace := 500 * time.Millisecond
	setRateLimits(t, 2*time.Second, grace, 1<<20)
	isolateSenders(t)
	topic := SyncTopic
	frame := encodeFrame(bytes.Repeat([]byte{'t'}, 1<<20))

	// The write itself fails with errWriteTooSlow shortly after the grace.
	ec, _ := throttledEncryptedPeer(t, topic, 50*time.Millisecond)
	start := time.Now()
	err := writeEncodedFrame(ec, frame)
	took := time.Since(start)
	if !errors.Is(err, errWriteTooSlow) {
		t.Fatalf("a trickled write ended with %v, want errWriteTooSlow", err)
	}
	if took < grace || took > grace+time.Second {
		t.Fatalf("the trickler was cut after %v, want shortly after the %v grace", took, grace)
	}

	// A peer that stops altogether after the first records is cut at the
	// moment it falls below the rate (here the grace), not at the next
	// stall boundary (2 s): the blocked write's deadline is the rate's.
	stopped, _ := throttledEncryptedPeerN(t, topic, 10*time.Millisecond, 4)
	start = time.Now()
	err = writeEncodedFrame(stopped, frame)
	took = time.Since(start)
	if !errors.Is(err, errWriteTooSlow) {
		t.Fatalf("a stopped reader's write ended with %v, want errWriteTooSlow", err)
	}
	if took > grace+500*time.Millisecond {
		t.Fatalf("a stopped reader was cut after %v, want at the %v grace, before the 2 s stall timeout", took, grace)
	}

	// Through the sender: closed, unregistered, queue and budget released.
	key := [4]byte{10, 88, 7, 1}
	conn, _ := throttledEncryptedPeer(t, topic, 50*time.Millisecond)
	registerSendConn(t, topic, key, conn)
	dispatch(topic, unicastMsg(key, bytes.Repeat([]byte{'t'}, 1<<20)))
	if topicQueued(topic) == 0 {
		t.Fatal("the large frame was not queued")
	}
	if !waitFor(grace+2*time.Second, func() bool {
		_, _, has := senderOf(conn)
		return !registered(topic, key) && !has && topicQueued(topic) == 0
	}) {
		t.Fatalf("the trickler was not closed and released (registered %v, queued %d)", registered(topic, key), topicQueued(topic))
	}
}

// TestReaderAboveMinRateServed: a peer taking one record per 50 ms
// (~330 KiB/s) against a scaled minimum rate of 200 KiB/s receives a
// 20-record frame whole, past the grace, and stays connected.
func TestReaderAboveMinRateServed(t *testing.T) {
	setRateLimits(t, 2*time.Second, 300*time.Millisecond, 200<<10)
	isolateSenders(t)
	topic := SyncTopic
	key := [4]byte{10, 88, 7, 2}
	conn, got := throttledEncryptedPeer(t, topic, 25*time.Millisecond)
	registerSendConn(t, topic, key, conn)
	body := make([]byte, 20*maxRecordPayload-frameHeaderLen)
	for i := range body {
		body[i] = byte(i * 7)
	}
	dispatch(topic, unicastMsg(key, body))
	select {
	case p := <-got:
		if !bytes.Equal(p, body) {
			t.Fatalf("frame arrived as %d bytes, want %d", len(p), len(body))
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the reader above the minimum rate did not receive the frame")
	}
	if !registered(topic, key) {
		t.Fatal("a reader above the minimum rate was closed")
	}
}
