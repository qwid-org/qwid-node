package clientrpc

import (
	"bytes"
	"net"
	"net/rpc"
	"sync/atomic"
	"testing"
	"time"
)

type fakeListener struct {
	sends   atomic.Int32
	dropAll atomic.Bool // close the connection after reading a request
	conns   atomic.Int32
}

type fakeRPC struct{ f *fakeListener }

func (r *fakeRPC) Send(line []byte, reply *[]byte) error {
	if bytes.Equal(line, heloProbe) {
		*reply = []byte("Hi0")
		return nil
	}
	r.f.sends.Add(1)
	if r.f.dropAll.Load() {
		select {} // never answers; the connection is closed by the server loop below
	}
	*reply = []byte("ok")
	return nil
}

func startFake(t *testing.T) (*fakeListener, string) {
	t.Helper()
	f := &fakeListener{}
	srv := rpc.NewServer()
	if err := srv.RegisterName("Listener", &fakeRPC{f}); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			f.conns.Add(1)
			go func() {
				if f.dropAll.Load() {
					go func() { time.Sleep(100 * time.Millisecond); c.Close() }()
				}
				srv.ServeConn(c)
			}()
		}
	}()
	return f, ln.Addr().String()
}

func resetClient(t *testing.T) {
	t.Helper()
	t.Cleanup(func() { disconnectDirect(); idleRedialAfter = 5 * time.Minute; nowFunc = time.Now })
}

func TestClientRedialsAfterIdle(t *testing.T) {
	resetClient(t)
	f, addr := startFake(t)
	if err := connectDirect(addr); err != nil {
		t.Fatal(err)
	}
	if string(Call([]byte("x"))) != "ok" {
		t.Fatal("first call failed")
	}
	if f.conns.Load() != 1 {
		t.Fatalf("conns=%d", f.conns.Load())
	}
	// Not idle: same connection.
	Call([]byte("x"))
	if f.conns.Load() != 1 {
		t.Fatalf("redialled while busy: conns=%d", f.conns.Load())
	}
	// Idle past the threshold: redialled before the call, and the call works.
	base := time.Now()
	nowFunc = func() time.Time { return base.Add(idleRedialAfter + time.Minute) }
	if string(Call([]byte("x"))) != "ok" {
		t.Fatal("call after idle failed")
	}
	if f.conns.Load() != 2 {
		t.Fatalf("expected a redial after idle: conns=%d", f.conns.Load())
	}
}

// A request written to a connection that then fails may have reached the node:
// it is never re-sent (TRAN must stay unambiguous).
func TestCallDoesNotResendAfterWrite(t *testing.T) {
	resetClient(t)
	f, addr := startFake(t)
	f.dropAll.Store(true)
	if err := connectDirect(addr); err != nil {
		t.Fatal(err)
	}
	reply := Call([]byte("TRAN"))
	if string(reply) != "Timeout" {
		t.Fatalf("reply=%q", reply)
	}
	time.Sleep(500 * time.Millisecond) // give a would-be retry time to happen
	if n := f.sends.Load(); n != 1 {
		t.Fatalf("request was delivered %d times, want exactly 1", n)
	}
}
