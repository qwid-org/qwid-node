package serverrpc

import (
	"net"
	"sync/atomic"
	"testing"
	"time"
)

// AUD-M8: an idle connection is closed after the read deadline and its slot freed.
func TestIdleConnectionIsClosedAndSlotFreed(t *testing.T) {
	atomic.StoreInt64(&rpcConnCount, 0)
	defer atomic.StoreInt64(&rpcConnCount, 0)
	saved := rpcReadIdleTimeout
	rpcReadIdleTimeout = 150 * time.Millisecond
	defer func() { rpcReadIdleTimeout = saved }()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		if !tryAcquireRPCSlot() {
			c.Close()
			return
		}
		serveRPCConn(c, "127.0.0.1")
	}()

	cl, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	deadline := time.Now().Add(3 * time.Second)
	for atomic.LoadInt64(&rpcConnCount) != 1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if atomic.LoadInt64(&rpcConnCount) != 1 {
		t.Fatal("slot was never taken")
	}
	// The client sends nothing; the server must drop it and free the slot.
	cl.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := cl.Read(make([]byte, 1)); err == nil {
		t.Fatal("expected the server to close the idle connection")
	} else if ne, ok := err.(net.Error); ok && ne.Timeout() {
		t.Fatal("server did not close the idle connection in time")
	}
	deadline = time.Now().Add(3 * time.Second)
	for atomic.LoadInt64(&rpcConnCount) != 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if c := atomic.LoadInt64(&rpcConnCount); c != 0 {
		t.Fatalf("slot not freed after idle close: %d", c)
	}
}
