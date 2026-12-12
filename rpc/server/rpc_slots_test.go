package serverrpc

// HOSTSUPPLY-04, R2-LEDGER-01 (server side): adopted from the research lanes
// r3-sweep-rpcserver (TestResearchF1_IdleConnectionsLockOutClients) and
// r2-ledger (TestResearchR2_TrickleKeepsEveryRPCSlot,
// TestResearchR2_ReconnectOnCloseKeepsTheSlots), on the package's ListenRPC
// (startTestRPC) with the deadlines shortened so several pass in seconds.

import (
	"fmt"
	"net"
	"net/rpc"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
)

// setRPCTimes shortens the idle deadline, the per-request deadline and the
// never-used eviction age for one test.
func setRPCTimes(t *testing.T, idle, request, unused time.Duration) {
	s1, s2, s3 := rpcReadIdleTimeout.get(), rpcRequestDeadline.get(), rpcEvictUnusedAfter.get()
	rpcReadIdleTimeout.set(idle)
	rpcRequestDeadline.set(request)
	rpcEvictUnusedAfter.set(unused)
	t.Cleanup(func() { rpcReadIdleTimeout.set(s1); rpcRequestDeadline.set(s2); rpcEvictUnusedAfter.set(s3) })
}

// newClientHELO is a new client's HELO, as the wallet tools, the Qt wallet,
// the web UI and a reconnecting website or explorer make it.
func newClientHELO() (string, error) {
	client, err := rpc.Dial("tcp", testRPCAddr)
	if err != nil {
		return "", err
	}
	defer client.Close()
	var reply []byte
	call := client.Go("Listener.Send", common.BytesToLenAndBytes([]byte("HELO")), &reply, make(chan *rpc.Call, 1))
	select {
	case d := <-call.Done:
		return string(reply), d.Error
	case <-time.After(3 * time.Second):
		return "", fmt.Errorf("no reply in 3s")
	}
}

// probeNewClients makes a new client's HELO every interval for d.
func probeNewClients(d, interval time.Duration) (ok, refused int, first string) {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(interval) {
		if r, err := newClientHELO(); err == nil && strings.HasPrefix(r, "Hi") {
			ok++
		} else {
			refused++
			if first == "" {
				first = fmt.Sprintf("%q %v", r, err)
			}
		}
	}
	return
}

// TestRPCIdleSocketsDoNotLockOutClients: 63 sockets that send nothing and one
// working connection fill the cap; once the sockets are older than
// rpcEvictUnusedAfter a new client evicts one, and the working connection
// keeps its slot.
func TestRPCIdleSocketsDoNotLockOutClients(t *testing.T) {
	startTestRPC(t)
	setRPCTimes(t, rpcReadIdleTimeout.get(), rpcRequestDeadline.get(), time.Second)
	held, err := rpc.Dial("tcp", testRPCAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	heldCall := func() string {
		var reply []byte
		if err := held.Call("Listener.Send", common.BytesToLenAndBytes([]byte("HELO")), &reply); err != nil {
			return "error: " + err.Error()
		}
		return string(reply)
	}
	if r := heldCall(); !strings.HasPrefix(r, "Hi") {
		t.Fatalf("control on the held connection failed: %q", r)
	}
	var idle []net.Conn
	defer func() {
		for _, c := range idle {
			c.Close()
		}
	}()
	for i := 0; i < common.MaxConcurrentRPCConnections-1; i++ {
		c, err := net.Dial("tcp", testRPCAddr)
		if err != nil {
			t.Fatal(err)
		}
		idle = append(idle, c)
	}
	if !waitSlots(int64(common.MaxConcurrentRPCConnections), 5*time.Second) {
		t.Fatalf("slots: %d", rpcSlotsInUse())
	}
	r1, err1 := newClientHELO()
	time.Sleep(1500 * time.Millisecond)
	r2, err2 := newClientHELO()
	stillServed := heldCall()
	t.Logf("%d idle sockets: a new call at once %q (%v), 1.5 s later %q (%v); the held connection %q",
		len(idle), r1, err1, r2, err2, stillServed)
	if err2 != nil || !strings.HasPrefix(r2, "Hi") {
		t.Fatalf("%d idle unauthenticated sockets refuse every NEW RPC connection past rpcEvictUnusedAfter", len(idle))
	}
	if !strings.HasPrefix(stillServed, "Hi") {
		t.Fatal("the working connection lost its slot")
	}
}

// TestRPCTrickleKeepsNoSlotFromNewClients: every slot holds an unfinished
// 1 MiB request trickled one byte per half idle deadline; new clients are
// served once the per-request deadline closes them.
func TestRPCTrickleKeepsNoSlotFromNewClients(t *testing.T) {
	startTestRPC(t)
	const idle = 2 * time.Second
	setRPCTimes(t, idle, idle, rpcEvictUnusedAfter.get())
	var socks []net.Conn
	defer func() {
		for _, c := range socks {
			c.Close()
		}
	}()
	for i := 0; i < common.MaxConcurrentRPCConnections; i++ {
		c, err := net.Dial("tcp", testRPCAddr)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = c.Write(append(sendHeader(), gobBytesPrefix(1<<20)...))
		socks = append(socks, c)
	}
	if !waitSlots(int64(common.MaxConcurrentRPCConnections), 5*time.Second) {
		t.Fatalf("slots: %d", rpcSlotsInUse())
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	var wrote, dead atomic.Int64
	wg.Add(1)
	go func() {
		defer wg.Done()
		tk := time.NewTicker(idle / 2)
		defer tk.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tk.C:
				for _, c := range socks {
					if _, err := c.Write([]byte{'A'}); err != nil {
						dead.Add(1)
					} else {
						wrote.Add(1)
					}
				}
			}
		}
	}()
	ok, refused, first := probeNewClients(4*idle, 500*time.Millisecond)
	close(stop)
	wg.Wait()
	t.Logf("%d sockets trickling 1 byte per %s: %d new calls answered, %d refused (first: %s); trickle writes ok=%d failed=%d",
		len(socks), idle/2, ok, refused, first, wrote.Load(), dead.Load())
	if ok == 0 {
		t.Fatalf("one byte per %s per socket keeps all %d RPC slots: every new connection refused (%d)", idle/2, len(socks), refused)
	}
}

// TestRPCReconnectOnCloseKeepsNoSlots: clients that send nothing and dial
// again whenever the server closes their socket hold every slot; new clients
// are served anyway, by evicting sockets never used past rpcEvictUnusedAfter.
func TestRPCReconnectOnCloseKeepsNoSlots(t *testing.T) {
	startTestRPC(t)
	const idle = 2 * time.Second
	setRPCTimes(t, idle, rpcRequestDeadline.get(), 500*time.Millisecond)
	stop := make(chan struct{})
	var mu sync.Mutex
	var live []net.Conn
	var redials atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < common.MaxConcurrentRPCConnections; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]byte, 1)
			for {
				select {
				case <-stop:
					return
				default:
				}
				c, err := net.Dial("tcp", testRPCAddr)
				if err != nil {
					time.Sleep(time.Millisecond)
					continue
				}
				mu.Lock()
				live = append(live, c)
				mu.Unlock()
				at := time.Now()
				_, _ = c.Read(buf) // returns when the server closes it
				c.Close()
				redials.Add(1)
				if time.Since(at) < 100*time.Millisecond {
					time.Sleep(5 * time.Millisecond) // refused at accept: back off a little
				}
			}
		}()
	}
	waitSlots(int64(common.MaxConcurrentRPCConnections), 5*time.Second)
	ok, refused, first := probeNewClients(4*idle, 250*time.Millisecond)
	close(stop)
	mu.Lock()
	for _, c := range live {
		c.Close()
	}
	mu.Unlock()
	wg.Wait()
	t.Logf("%d clients redialling on close: %d new calls answered, %d refused (first: %s); redials %d",
		common.MaxConcurrentRPCConnections, ok, refused, first, redials.Load())
	if refused > 0 && refused >= 3*ok {
		t.Fatalf("redialling on close keeps the RPC slots: %d of %d new calls refused", refused, ok+refused)
	}
}
