package serverrpc

import (
	"net"
	"testing"
	"time"
)

// AUD-M8: an idle connection is closed after the read deadline and its slot freed.
func TestIdleConnectionIsClosedAndSlotFreed(t *testing.T) {
	emptyRPCTable(t)
	saved := rpcReadIdleTimeout.get()
	rpcReadIdleTimeout.set(150 * time.Millisecond)
	defer rpcReadIdleTimeout.set(saved)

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
		cc := newLimitedCodec(&idleDeadlineConn{Conn: c, idle: rpcReadIdleTimeout.get()})
		if !admitRPCConn(cc, time.Now()) {
			c.Close()
			return
		}
		serveRPCConn(cc, "127.0.0.1")
	}()

	cl, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	deadline := time.Now().Add(3 * time.Second)
	for rpcSlotsInUse() != 1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if rpcSlotsInUse() != 1 {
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
	for rpcSlotsInUse() != 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if c := rpcSlotsInUse(); c != 0 {
		t.Fatalf("slot not freed after idle close: %d", c)
	}
}
