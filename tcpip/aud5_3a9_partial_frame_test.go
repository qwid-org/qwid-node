package tcpip

import (
	"encoding/binary"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
)

// fakeFrameClock replaces the partial-frame clock and the idle read wait of
// the accepted receive loop for one test. Callers stop every loop they start
// before the test ends.
func fakeFrameClock(t *testing.T, start time.Time, idleWait time.Duration) *atomic.Int64 {
	t.Helper()
	var now atomic.Int64
	now.Store(start.UnixNano())
	savedNow, savedWait := frameNow, acceptedIdleReadWait
	frameNow = func() time.Time { return time.Unix(0, now.Load()) }
	acceptedIdleReadWait = idleWait
	t.Cleanup(func() { frameNow, acceptedIdleReadWait = savedNow, savedWait })
	return &now
}

func frameHeader(size uint32) []byte {
	h := make([]byte, frameHeaderLen)
	copy(h, common.MessageInitialization[:])
	binary.BigEndian.PutUint32(h[4:], size)
	return h
}

// runAccepted starts acceptedReceiveLoop on the near end of a pipe and
// returns the far end and a channel closed when the loop returns.
func runAccepted(t *testing.T, topic [2]byte) (net.Conn, net.Conn, <-chan struct{}) {
	t.Helper()
	resetHandlesForEviction(t)
	src, id := [4]byte{203, 0, 113, 93}, nodeIDn(93)
	key := HandleForPeer(id, src)
	near, far := net.Pipe()
	done := make(chan struct{})
	go func() {
		acceptedReceiveLoop(topic, key, src, id, near)
		close(done)
	}()
	t.Cleanup(func() {
		far.Close()
		near.Close()
		<-done
	})
	return near, far, done
}

func stillRunning(done <-chan struct{}, wait time.Duration) bool {
	select {
	case <-done:
		return false
	case <-time.After(wait):
		return true
	}
}

// NETWORK-05: a frame header declaring 1 MiB and then silence. The frame
// must complete within frameDeadline(1 MiB) of its start: the sender's own
// overall deadline for that frame (4 s + 16 s) plus partialFrameSlack (64 s).
// Up to then the connection stays; past it the connection is closed.
func TestPartialFrameDeadline(t *testing.T) {
	const size = 1 << 20
	want := 4*time.Second + 16*time.Second + partialFrameSlack
	if got := frameDeadline(size, true); got != want {
		t.Fatalf("frameDeadline(1 MiB) = %v, want %v", got, want)
	}
	start := time.Unix(1_000_000, 0)
	now := fakeFrameClock(t, start, 200*time.Millisecond)
	_, far, done := runAccepted(t, SyncTopic)
	go far.Write(append(frameHeader(size), make([]byte, 100)...))

	time.Sleep(200 * time.Millisecond)
	now.Store(start.Add(want - time.Second).UnixNano())
	if !stillRunning(done, 1500*time.Millisecond) {
		t.Fatal("connection closed before the partial frame's deadline")
	}
	now.Store(start.Add(want + time.Second).UnixNano())
	if stillRunning(done, 3*time.Second) {
		t.Fatal("connection still open after the partial frame's deadline")
	}
	far.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := far.Read(make([]byte, 1)); err == nil {
		t.Fatal("overdue connection not closed")
	}
}

// NETWORK-05: no idle close - an accepted link that never starts a frame is
// our send leg and stays open however long it is silent.
func TestSilentAcceptedLinkStaysOpen(t *testing.T) {
	start := time.Unix(2_000_000, 0)
	now := fakeFrameClock(t, start, 20*time.Millisecond)
	_, _, done := runAccepted(t, SyncTopic)
	now.Store(start.Add(10 * time.Minute).UnixNano())
	if !stillRunning(done, 500*time.Millisecond) {
		t.Fatal("a silent accepted link was closed")
	}
	fa := frameAssembler{topic: SyncTopic}
	fa.noteClock(start)
	if fa.overdue(start.Add(time.Hour)) {
		t.Fatal("an assembler with no frame started is overdue")
	}
}

// NETWORK-05: the clock runs only while a frame is partial - it is cleared
// when the frame completes, restarted for a frame that begins in the same
// read, and an incomplete header has the 4 s deadline.
func TestPartialFrameClock(t *testing.T) {
	t0 := time.Unix(3_000_000, 0)
	fa := frameAssembler{topic: SyncTopic}
	body := make([]byte, 64<<10)
	frame := append(frameHeader(uint32(len(body))), body...)

	// A frame arriving in two reads within its deadline completes; the clock
	// clears.
	fa.push(frame[:1000])
	fa.noteClock(t0)
	d := frameDeadline(int64(len(body)), true)
	if fa.overdue(t0.Add(d - time.Second)) {
		t.Fatal("overdue before its deadline")
	}
	if !fa.overdue(t0.Add(d + time.Second)) {
		t.Fatal("not overdue after its deadline")
	}
	p, _ := fa.push(frame[1000:])
	fa.noteClock(t0.Add(d - time.Second))
	if len(p) != 1 || fa.overdue(t0.Add(24*time.Hour)) {
		t.Fatalf("completed frame: %d payloads, overdue %v", len(p), fa.overdue(t0.Add(24*time.Hour)))
	}

	// The tail of one frame and the head of the next in one read: the next
	// frame's clock starts when the read's messages were handled, not before.
	fa.push(frame[:500])
	fa.noteClock(t0)
	chunk := append(append([]byte(nil), frame[500:]...), frame[:500]...)
	fa.push(chunk)
	handled := t0.Add(30 * time.Second) // our own handler time
	fa.noteClock(handled)
	if fa.overdue(handled.Add(d - time.Second)) {
		t.Fatal("the next frame's clock counted the time before it started")
	}
	if !fa.overdue(handled.Add(d + time.Second)) {
		t.Fatal("the next frame's clock did not run")
	}

	// An incomplete header: 4 s.
	fb := frameAssembler{topic: SyncTopic}
	fb.push(frame[:3])
	fb.noteClock(t0)
	if fb.overdue(t0.Add(4*time.Second - time.Millisecond)) {
		t.Fatal("incomplete header overdue before 4 s")
	}
	if !fb.overdue(t0.Add(4*time.Second + time.Millisecond)) {
		t.Fatal("incomplete header not overdue after 4 s")
	}
}

// NETWORK-05 against the sender: for every frame size, our read deadline is
// at least the sender's overall write deadline for the same frame
// (writeEncodedFrame: 4 s + encoded bytes / 64 KiB s) plus the slack for
// bytes its kernel accepted before that deadline: max(64 s, half the
// sender's deadline) (M-5). An honest sender that finishes within its own
// bound is never cut.
func TestPartialFrameDeadlineCoversSender(t *testing.T) {
	for _, size := range []int64{1, 1000, 64<<10 - frameHeaderLen, 64 << 10, 1 << 20, 3 << 20, 16 << 20, int64(common.MaxMsgSizeSync)} {
		sender := 4*time.Second + time.Duration((size+frameHeaderLen)/(64*1024))*time.Second
		slack := max(partialFrameSlack, sender/2)
		if got := frameDeadline(size, true); got < sender+slack {
			t.Fatalf("size %d: read deadline %v below the sender's %v + slack %v", size, got, sender, slack)
		}
	}
	// 16 MiB: 4 s + 256 s, and half of that, 130 s, of slack (a 4 MiB buffer
	// behind 16 MiB drains in up to ~87 s).
	if got, want := frameDeadline(16<<20, true), 390*time.Second; got != want {
		t.Fatalf("frameDeadline(16 MiB) = %v, want %v", got, want)
	}
}

// M-6: an over-long frame - skipped, never buffered - has the deadline of the
// largest frame its topic accepts, not one sized by its declared 4 GiB.
func TestOverlongFrameDeadlineClamped(t *testing.T) {
	t0 := time.Unix(4_000_000, 0)
	fa := frameAssembler{topic: SyncTopic}
	if _, violation := fa.push(append(frameHeader(0xFFFFFFFF), 1, 2, 3)); !violation {
		t.Fatal("over-long frame not flagged")
	}
	fa.noteClock(t0)
	due, ok := fa.dueBy()
	if !ok {
		t.Fatal("skipping frame has no deadline")
	}
	if got, want := due.Sub(t0), frameDeadline(int64(MaxMessageSizeForTopic(SyncTopic)), true); got != want {
		t.Fatalf("skipped frame deadline %v, want the topic cap's %v", got, want)
	}
}
