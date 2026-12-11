package tcpip

import (
	"net"
	"syscall"
	"testing"
	"time"
)

// NP-H12 / LEDGER-09: an outbound dial gives up at the handshake's deadline.
// A listener whose accept queue is full drops further SYNs, as a blackholed
// address does: the connect hangs in the kernel's SYN retries until the
// dial's own deadline ends it.
func TestDialPeerGivesUpAtTheHandshakeDeadline(t *testing.T) {
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Skipf("no raw socket: %v", err)
	}
	t.Cleanup(func() { syscall.Close(fd) })
	if err := syscall.Bind(fd, &syscall.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Listen(fd, 0); err != nil {
		t.Fatal(err)
	}
	sa, err := syscall.Getsockname(fd)
	if err != nil {
		t.Fatal(err)
	}
	addr := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: sa.(*syscall.SockaddrInet4).Port}
	setHandshakeTimeoutsForTest(t, 5*time.Second, 5*time.Second, 300*time.Millisecond)

	// Fill the accept queue (never accepted); a dial that still connects at
	// once means this kernel does not drop SYNs on a full queue.
	for i := 0; ; i++ {
		c, err := net.DialTimeout("tcp", addr.String(), 500*time.Millisecond)
		if err != nil {
			break
		}
		t.Cleanup(func() { c.Close() })
		if i == 8 {
			t.Skip("the kernel accepts connections past a full accept queue")
		}
	}

	done := make(chan error, 1)
	start := time.Now()
	go func() {
		c, err := dialPeer(addr)
		if c != nil {
			c.Close()
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("dial to a full accept queue connected")
		}
		if d := time.Since(start); d > 3*time.Second {
			t.Fatalf("dial gave up after %v, want about the handshake deadline (300ms)", d)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("dial to an address that drops SYNs still pending after 10 s: no connect deadline")
	}
}
