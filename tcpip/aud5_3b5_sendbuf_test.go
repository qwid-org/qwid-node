//go:build linux

package tcpip

import (
	"errors"
	"io"
	"net"
	"syscall"
	"testing"
	"time"
)

// AUD5-3B-5 (design section 5 item 1): every peer socket but the node's own
// self-nonce link gets a 512 KiB send buffer, set on the raw TCP connection
// next to the keepalive and before the handshake. Linux caps the request at
// net.core.wmem_max and doubles it, so the tests read the effective value
// back instead of assuming it.

// loopbackPair dials a loopback listener and returns the dialled and the
// accepted ends.
func loopbackPair(t *testing.T) (*net.TCPConn, *net.TCPConn) {
	t.Helper()
	ln, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan *net.TCPConn, 1)
	go func() {
		c, err := ln.AcceptTCP()
		if err != nil {
			accepted <- nil
			return
		}
		accepted <- c
	}()
	d, err := net.DialTCP("tcp", nil, ln.Addr().(*net.TCPAddr))
	if err != nil {
		t.Fatal(err)
	}
	a := <-accepted
	if a == nil {
		d.Close()
		t.Fatal("accept failed")
	}
	t.Cleanup(func() { d.Close(); a.Close() })
	return d, a
}

// sockoptInt reads one integer socket option of c.
func sockoptInt(t *testing.T, c *net.TCPConn, level, opt int) int {
	t.Helper()
	rc, err := c.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var v int
	var gerr error
	if err := rc.Control(func(fd uintptr) {
		v, gerr = syscall.GetsockoptInt(int(fd), level, opt)
	}); err != nil {
		t.Fatal(err)
	}
	if gerr != nil {
		t.Fatal(gerr)
	}
	return v
}

func sndbuf(t *testing.T, c *net.TCPConn) int {
	return sockoptInt(t, c, syscall.SOL_SOCKET, syscall.SO_SNDBUF)
}

// TestSendBufferCappedExceptSelfNonce: on a peer topic the send buffer is
// set (the effective value at most twice the request); on the self-nonce
// topic it is left to the kernel; keepalive is on, with a 30 s idle time,
// on both.
func TestSendBufferCappedExceptSelfNonce(t *testing.T) {
	for _, tc := range []struct {
		name   string
		topic  [2]byte
		capped bool
	}{
		{"nonce", NonceTopic, true},
		{"transactions", TransactionTopic, true},
		{"sync", SyncTopic, true},
		{"self-nonce", SelfNonceTopic, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, side := range []string{"dialled", "accepted"} {
				d, a := loopbackPair(t)
				c := d
				if side == "accepted" {
					c = a
				}
				before := sndbuf(t, c)
				tuneTCPConn(c, tc.topic)
				after := sndbuf(t, c)
				t.Logf("%s %s: SO_SNDBUF %d -> %d", tc.name, side, before, after)
				if tc.capped {
					if after == before {
						t.Fatalf("%s end: SO_SNDBUF unchanged (%d), want the 512 KiB request applied", side, after)
					}
					if after > 2*peerSendBufferBytes {
						t.Fatalf("%s end: SO_SNDBUF %d, want at most %d", side, after, 2*peerSendBufferBytes)
					}
				} else if after != before {
					t.Fatalf("%s end: the self-nonce link's SO_SNDBUF changed %d -> %d", side, before, after)
				}
				if ka := sockoptInt(t, c, syscall.SOL_SOCKET, syscall.SO_KEEPALIVE); ka == 0 {
					t.Fatalf("%s end: keepalive off", side)
				}
				if idle := sockoptInt(t, c, syscall.IPPROTO_TCP, syscall.TCP_KEEPIDLE); idle != 30 {
					t.Fatalf("%s end: TCP_KEEPIDLE %d, want 30", side, idle)
				}
			}
		})
	}
}

// TestCappedBufferHealthyPeerGetsMaxFrame: over loopback a reading peer
// receives a 16 MiB frame through the encrypted, sliced writer with the
// capped send buffer and stage 3A's write rules as they are, well inside the
// frame's size-based deadline.
func TestCappedBufferHealthyPeerGetsMaxFrame(t *testing.T) {
	d, a := loopbackPair(t)
	tuneTCPConn(d, SyncTopic)
	t.Logf("effective SO_SNDBUF %d", sndbuf(t, d))
	ec, err := newEncryptedConn(d, testKeys(t))
	if err != nil {
		t.Fatal(err)
	}
	read := make(chan int64, 1)
	go func() {
		n, _ := io.Copy(io.Discard, a)
		read <- n
	}()
	frame := encodeFrame(make([]byte, 16<<20))
	deadline := 4*time.Second + time.Duration(len(frame)/(64*1024))*time.Second
	start := time.Now()
	if err := writeEncodedFrame(ec, frame); err != nil {
		t.Fatalf("a 16 MiB frame to a reading peer failed: %v", err)
	}
	took := time.Since(start)
	t.Logf("16 MiB frame written in %v (deadline %v)", took, deadline)
	if took > deadline/4 {
		t.Fatalf("the frame took %v, want well inside its deadline %v", took, deadline)
	}
	d.Close()
	select {
	case n := <-read:
		if n < int64(len(frame)) {
			t.Fatalf("the peer read %d bytes, want at least %d", n, len(frame))
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the reader did not finish")
	}
}

// setWriteRate replaces writeMinRate and writeRateGrace for one test.
func setWriteRate(t *testing.T, rate int64, grace time.Duration) {
	t.Helper()
	savedRate, savedGrace := writeMinRate, writeRateGrace
	writeMinRate, writeRateGrace = rate, grace
	t.Cleanup(func() { writeMinRate, writeRateGrace = savedRate, savedGrace })
}

// TestCappedBufferNonReaderCutByBuffer: a peer that never reads takes no
// more than the capped send buffer plus its own receive buffer before the
// minimum-rate rule cuts the write, so the cut comes after about
// (that amount) / writeMinRate. The rate is raised and the grace shortened
// so the test runs in seconds; the bytes taken, and so the cut under the
// real 16 KiB/s, are what the buffer decides. Without the cap loopback
// autotunes the send buffer up to tcp_wmem's maximum (4 MiB by default).
func TestCappedBufferNonReaderCutByBuffer(t *testing.T) {
	const rate = 256 << 10
	setWriteRate(t, rate, 100*time.Millisecond)
	d, a := loopbackPair(t)
	tuneTCPConn(d, SyncTopic)
	sc := &stallConn{Conn: d}
	_ = sc.SetWriteDeadline(time.Now().Add(260 * time.Second))
	start := time.Now()
	n, err := sc.Write(make([]byte, 16<<20))
	took := time.Since(start)
	if !errors.Is(err, errWriteTooSlow) {
		t.Fatalf("a write nobody reads: got %v after %d bytes, want errWriteTooSlow", err, n)
	}
	eff, peerRcv := sndbuf(t, d), sockoptInt(t, a, syscall.SOL_SOCKET, syscall.SO_RCVBUF)
	bound := 2*peerSendBufferBytes + peerRcv + writeSliceBytes
	t.Logf("non-reader: %d bytes taken in %v (SO_SNDBUF %d, peer SO_RCVBUF %d, bound %d); under the real %d B/s the cut comes after about %v",
		n, took, eff, peerRcv, bound, 16<<10, time.Duration(float64(n)/float64(16<<10)*float64(time.Second)).Truncate(time.Second))
	if n > bound {
		t.Fatalf("the kernel took %d bytes from a non-reading peer's write, want at most %d (capped send buffer + peer receive buffer + one slice)", n, bound)
	}
	if max := time.Duration(float64(bound)/rate*float64(time.Second)) + 2*time.Second; took > max {
		t.Fatalf("the non-reader was cut after %v, want at most %v", took, max)
	}
}
