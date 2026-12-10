package tcpip

import (
	"errors"
	"io"
	"net"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
)

// R3-NETWORK-05 and R4-NETWORK-03 (fix plan 06): from writeRateGrace on a
// frame must keep the average rate that finishes it by its own size-based
// deadline (frameMinRate), and no part of a topic's budget is reserved.

// scheduleConn is a peer that takes bytes at rate after taking buffer bytes
// at once (the kernel's buffers), on a fake clock. A write past the write
// deadline takes what the peer took by then and times out.
type scheduleConn struct {
	net.Conn
	now    *time.Time
	rate   float64
	buffer int64
	start  time.Time
	taken  int64
	dl     time.Time
}

func (c *scheduleConn) SetWriteDeadline(t time.Time) error { c.dl = t; return nil }

func (c *scheduleConn) Write(p []byte) (int, error) {
	if c.start.IsZero() {
		c.start = *c.now
	}
	takenBy := func(t time.Time) int64 {
		return c.buffer + int64(c.rate*t.Sub(c.start).Seconds())
	}
	need := c.taken + int64(len(p))
	at := *c.now
	if need > takenBy(at) {
		at = c.start.Add(time.Duration(float64(need-c.buffer) / c.rate * float64(time.Second)))
	}
	if !c.dl.IsZero() && at.After(c.dl) {
		*c.now = c.dl
		n := max(0, min(int64(len(p)), takenBy(c.dl)-c.taken))
		c.taken += n
		return int(n), os.ErrDeadlineExceeded
	}
	*c.now = at
	c.taken = need
	return len(p), nil
}

func TestFrameScheduleMatchesDeadline(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	saved := stallNow
	stallNow = func() time.Time { return now }
	t.Cleanup(func() { stallNow = saved })
	const buffer = 2 * 64 << 10 // two slices the kernel takes ahead of the reader
	for _, n := range []int{1 << 10, 64 << 10, 76 << 10, 1 << 20, 4 << 20, 12 << 20, 16 << 20} {
		d, rate := frameWriteDeadline(n), frameMinRate(n)
		if want := max(writeMinRate, int64(float64(n)/d.Seconds())); rate != want {
			t.Fatalf("%d bytes: rate %d, want %d", n, rate, want)
		}
		run := func(r float64) (error, time.Duration) {
			fake := &scheduleConn{now: &now, rate: r, buffer: buffer}
			sc := &stallConn{Conn: fake}
			start := now
			_ = sc.beginFrame(n)
			_, err := sc.Write(make([]byte, n))
			return err, now.Sub(start)
		}
		if err, took := run(float64(rate)); err != nil || took > d {
			t.Fatalf("%d bytes read at the schedule rate %d B/s: %v after %v (deadline %v)", n, rate, err, took, d)
		}
		if n < 4<<20 {
			continue // the buffer and the grace cover most of a smaller frame
		}
		err, took := run(0.9 * float64(rate))
		if !errors.Is(err, errWriteTooSlow) || took >= d {
			t.Fatalf("%d bytes read at 0.9 x %d B/s: %v after %v, want errWriteTooSlow before the %v deadline", n, rate, err, took, d)
		}
		t.Logf("%d bytes: deadline %v, rate %d B/s; at 0.9 x the rate cut after %v", n, d, rate, took.Truncate(time.Millisecond))
	}
}

// trickleScenario: nTrickle peers that read at 20 KiB/s (above writeMinRate)
// are each sent one frame at the sync cap; then the honest peer is sent a
// large frame every second until one arrives or within passes. warm sends
// every peer a 20 KiB frame first (what the removed reserve called a healthy
// peer). It returns when the honest frame arrived after its first send.
func trickleScenario(t *testing.T, nTrickle int, warm bool, within time.Duration) (time.Duration, bool) {
	t.Helper()
	resetHandles(t)
	defer resetHandles(t)
	topic := SyncTopic
	if !waitFor(10*time.Second, func() bool { return topicQueued(topic) == 0 }) {
		t.Fatal("setup: the topic budget is not empty")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accept := func() net.Conn {
		c, err := ln.Accept()
		if err != nil {
			t.Fatal(err)
		}
		_ = c.(*net.TCPConn).SetWriteBuffer(peerSendBufferBytes)
		return c
	}
	honestClient, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer honestClient.Close()
	honestSrv := accept()
	arrivals := make(chan int, 64)
	go func() {
		fa := frameAssembler{topic: topic}
		buf := make([]byte, 64*1024)
		for {
			n, err := honestClient.Read(buf)
			if err != nil {
				return
			}
			p, _ := fa.push(buf[:n])
			for _, m := range p {
				arrivals <- len(m)
			}
		}
	}()
	honestIP := [4]byte{198, 51, 100, 1}
	hHonest := HandleForPeer(nodeIDn(1), honestIP)
	conns := map[[4]byte]net.Conn{hHonest: honestSrv}
	var trickle [][4]byte
	var trickleSrv []net.Conn
	stop := make(chan struct{})
	defer close(stop)
	for i := 0; i < nTrickle; i++ {
		d := net.Dialer{Control: func(_, _ string, c syscall.RawConn) error {
			return c.Control(func(fd uintptr) { _ = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF, 4096) })
		}}
		c, err := d.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		srv := accept()
		go func(c net.Conn) { // 2 KiB every 100 ms = 20 KiB/s
			b := make([]byte, 2048)
			for {
				select {
				case <-stop:
					return
				case <-time.After(100 * time.Millisecond):
				}
				_ = c.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
				_, _ = io.ReadFull(c, b)
			}
		}(c)
		h := HandleForPeer(nodeIDn(uint32(10+i)), [4]byte{203, 0, 113, byte(i + 1)})
		conns[h] = srv
		trickle = append(trickle, h)
		trickleSrv = append(trickleSrv, srv)
	}
	ips := [][4]byte{honestIP}
	for i := 0; i < nTrickle; i++ {
		ips = append(ips, [4]byte{203, 0, 113, byte(i + 1)})
	}
	PeersMutex.Lock()
	saved := tcpConnections[topic]
	tcpConnections[topic] = conns
	for _, ip := range ips {
		validPeersConnected[ip] = common.ConnectionMaxTries
	}
	PeersMutex.Unlock()
	defer func() {
		PeersMutex.Lock()
		tcpConnections[topic] = saved
		for _, ip := range ips {
			delete(validPeersConnected, ip)
		}
		PeersMutex.Unlock()
		for _, s := range trickleSrv {
			s.Close()
			stopSender(s)
		}
		honestSrv.Close()
		stopSender(honestSrv)
	}()
	if warm {
		w := make([]byte, 20<<10) // counted (> smallFrameBytes), fits the kernel buffer
		dispatch(topic, unicastMsg(hHonest, w))
		select {
		case <-arrivals:
		case <-time.After(5 * time.Second):
			t.Fatal("setup: honest warm-up frame not delivered")
		}
		for _, h := range trickle {
			dispatch(topic, unicastMsg(h, w))
		}
	}
	big := int(MaxMessageSizeForTopic(topic)) - 16
	for _, h := range trickle {
		dispatch(topic, unicastMsg(h, make([]byte, big)))
	}
	time.Sleep(time.Second)
	first := time.Now()
	for time.Since(first) < within {
		dispatch(topic, unicastMsg(hHonest, make([]byte, big)))
		wait := time.After(time.Second)
	collect:
		for {
			select {
			case n := <-arrivals:
				if n > 1000 {
					return time.Since(first), true
				}
			case <-wait:
				break collect
			}
		}
	}
	return within, false
}

// Port of run 3's TestResearchR3TopicBudgetPinnedByTrickleReaders: eight
// peers reading at 20 KiB/s held the sync topic's 8 frame caps for the
// 260 s deadline; now they are cut about writeRateGrace in.
func TestTrickleReadersReleaseTheTopicBudget(t *testing.T) {
	isolateSenders(t)
	took, ok := trickleScenario(t, topicFrameBudget, false, 15*time.Second)
	t.Logf("%d readers at 20 KiB/s hold the sync budget: honest large frame arrived %v after its first send (%v)", topicFrameBudget, ok, took.Truncate(time.Millisecond))
	if !ok {
		t.Fatalf("no large frame reached the honest peer within %v while %d trickling peers hold the topic budget", took, topicFrameBudget)
	}
}

// Port of run 4's TestResearchR4TopicReserveTakenByCheapHealth: no cap is
// reserved. With 7 trickle readers one cap is free and the honest frame
// passes at once (S1, S2); with 8 made "healthy" by one unread 20 KiB frame
// each, it passes once the schedule rule cuts them (S3).
func TestNoTopicReserve(t *testing.T) {
	isolateSenders(t)
	for _, sc := range []struct {
		name   string
		n      int
		warm   bool
		within time.Duration
	}{
		{"S1 seven trickle readers, cold honest peer", topicFrameBudget - 1, false, 4 * time.Second},
		{"S2 seven trickle readers, warm honest peer", topicFrameBudget - 1, true, 4 * time.Second},
		{"S3 eight warm trickle readers", topicFrameBudget, true, 15 * time.Second},
	} {
		took, ok := trickleScenario(t, sc.n, sc.warm, sc.within)
		t.Logf("%s: honest large frame arrived %v after %v", sc.name, ok, took.Truncate(time.Millisecond))
		if !ok {
			t.Fatalf("%s: no large frame reached the honest peer within %v", sc.name, sc.within)
		}
	}
}
