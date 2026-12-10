package serverrpc

import (
	"net"
	"testing"
	"time"
)

// LEDGER-07: the RPC listener binds loopback unless RPC_BIND_ADDRESS says
// otherwise, and a connection from any other address is refused at accept,
// before it takes a slot, unless RPC_ALLOWED_IPS lists it.

func TestRPCBindsLoopbackByDefault(t *testing.T) {
	t.Setenv("RPC_BIND_ADDRESS", "")
	if h := rpcBindHost(); h != "127.0.0.1" {
		t.Fatalf("default bind host %q, want 127.0.0.1", h)
	}
	t.Setenv("RPC_BIND_ADDRESS", "10.0.0.5")
	if h := rpcBindHost(); h != "10.0.0.5" {
		t.Fatalf("bind host %q, want RPC_BIND_ADDRESS", h)
	}
}

// remoteConn is a pipe end that claims another remote address.
type remoteConn struct {
	net.Conn
	remote net.Addr
}

func (c remoteConn) RemoteAddr() net.Addr { return c.remote }

func TestUnlistedRemoteRefusedAtAccept(t *testing.T) {
	emptyRPCTable(t)
	t.Setenv("RPC_ALLOWED_IPS", " 192.0.2.8, 2001:db8::1 ,not-an-ip")
	allowed := rpcAllowedIPs()
	try := func(ip string) (admitted bool) {
		t.Helper()
		server, client := net.Pipe()
		defer client.Close()
		acceptRPC(remoteConn{server, &net.TCPAddr{IP: net.ParseIP(ip), Port: 40000}}, allowed)
		admitted = rpcSlotsInUse() == 1
		client.Close()
		if !waitSlots(0, 3*time.Second) {
			t.Fatalf("%s: slot not freed", ip)
		}
		return admitted
	}
	for ip, want := range map[string]bool{
		"127.0.0.1": true, "127.0.0.2": true, "::1": true, // loopback
		"192.0.2.8": true, "2001:db8::1": true, // listed
		"192.0.2.7": false, "10.0.0.1": false, "2001:db8::2": false,
	} {
		if got := try(ip); got != want {
			t.Fatalf("source %s admitted=%v, want %v", ip, got, want)
		}
	}
	// A refused source takes no slot even at the cap's edge, and its
	// connection is closed.
	server, client := net.Pipe()
	acceptRPC(remoteConn{server, &net.TCPAddr{IP: net.ParseIP("192.0.2.7"), Port: 1}}, allowed)
	_ = client.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := client.Read(make([]byte, 1)); err == nil {
		t.Fatal("the refused connection is open")
	} else if ne, ok := err.(net.Error); ok && ne.Timeout() {
		t.Fatal("the refused connection was not closed")
	}
	if n := rpcSlotsInUse(); n != 0 {
		t.Fatalf("a refused source holds %d slots", n)
	}
}
