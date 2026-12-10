package clientrpc

// R2-LEDGER-01 (client side), adopted from the research lane r2-ledger
// (TestResearchR2_IdleClientDropsItsWorkingConnectionWhileSlotsAreHeld):
// while other sockets hold every RPC slot, a connected client that redials
// after an idle period keeps its working connection when the new one is not
// served (dialWorking's HELO probe). The real ListenRPC on port 19110 and the
// real client; only the client's clock (nowFunc) is moved.

import (
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	serverrpc "github.com/qwid-org/qwid-node/rpc/server"
	"github.com/qwid-org/qwid-node/tcpip"
)

const slotsHeldPort = 19110

var slotsHeldServerOnce sync.Once

func TestIdleClientKeepsItsWorkingConnectionWhileSlotsAreHeld(t *testing.T) {
	logger.InitLogger()
	addr := fmt.Sprintf("127.0.0.1:%d", slotsHeldPort)
	slotsHeldServerOnce.Do(func() {
		tcpip.Ports[tcpip.RPCTopic] = slotsHeldPort
		go serverrpc.ListenRPC() // a second Listen would be fatal
	})
	for i := 0; i < 100; i++ {
		if c, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
			c.Close()
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond) // the probe above frees its slot
	t.Cleanup(func() { disconnectDirect(); idleRedialAfter = 5 * time.Minute; nowFunc = time.Now })

	helo := common.BytesToLenAndBytes([]byte("HELO"))
	if err := connectDirect(addr); err != nil {
		t.Fatal(err)
	}
	if r := string(Call(helo)); !strings.HasPrefix(r, "Hi") {
		t.Fatalf("control: the connected client is not served: %q", r)
	}

	// Another local process takes every other slot. Silent sockets are enough
	// here: the node's own deadline is 10 minutes and the test takes seconds.
	var held []net.Conn
	defer func() {
		for _, c := range held {
			c.Close()
		}
	}()
	for i := 0; i < common.MaxConcurrentRPCConnections-1; i++ {
		c, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, c)
	}
	time.Sleep(300 * time.Millisecond)
	if r, err := net.Dial("tcp", addr); err == nil { // the cap is reached: accepted, then closed
		_ = r.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, rerr := r.Read(make([]byte, 1))
		r.Close()
		if ne, ok := rerr.(net.Error); rerr == nil || n > 0 || (ok && ne.Timeout()) {
			t.Fatalf("control: the slot cap was not reached (%d %v)", n, rerr)
		}
	}

	busy := string(Call(helo))
	t.Logf("slots held by other sockets; the connected client, not idle: %q", busy)
	if !strings.HasPrefix(busy, "Hi") {
		t.Fatalf("control: the connected client lost service before any idle period: %q", busy)
	}

	// The attacker also keeps a few dialers running that take any slot that
	// frees up (a refused dial costs it nothing; see R2-LEDGER-01).
	stopGrab := make(chan struct{})
	var grabMu sync.Mutex
	var grabbed []net.Conn
	var grabWG sync.WaitGroup
	for g := 0; g < 16; g++ {
		grabWG.Add(1)
		go func() {
			defer grabWG.Done()
			buf := make([]byte, 1)
			for {
				select {
				case <-stopGrab:
					return
				default:
				}
				c, err := net.Dial("tcp", addr)
				if err != nil {
					time.Sleep(time.Millisecond)
					continue
				}
				grabMu.Lock()
				grabbed = append(grabbed, c)
				grabMu.Unlock()
				at := time.Now()
				_, _ = c.Read(buf) // returns when the node closes it
				c.Close()
				if time.Since(at) < 100*time.Millisecond {
					time.Sleep(time.Millisecond)
				}
			}
		}()
	}
	stopGrabbers := func() {
		close(stopGrab)
		grabMu.Lock()
		for _, c := range grabbed {
			c.Close()
		}
		grabMu.Unlock()
		grabWG.Wait()
	}
	defer func() {
		select {
		case <-stopGrab:
		default:
			stopGrabbers()
		}
	}()
	time.Sleep(300 * time.Millisecond)
	still := string(Call(helo))
	t.Logf("with the dialers running, the connected client, not idle: %q", still)
	if !strings.HasPrefix(still, "Hi") {
		t.Fatalf("control: the connected client lost service before any idle period: %q", still)
	}

	// Quiet periods of six minutes with no call (a website at night), each
	// followed by a few calls. Every idle redial closes the working connection;
	// whether the client gets a slot back is a race with the dialers, and once
	// it loses one it stays out.
	var offset atomic.Int64
	nowFunc = func() time.Time { return time.Now().Add(time.Duration(offset.Load())) }
	lockedAt := 0
	var periods []string
	for period := 1; period <= 10 && lockedAt == 0; period++ {
		offset.Add(int64(6 * time.Minute))
		var rs []string
		for i := 0; i < 4; i++ {
			rs = append(rs, string(Call(helo)))
			time.Sleep(150 * time.Millisecond)
		}
		periods = append(periods, fmt.Sprintf("%d:%q", period, rs))
		if !strings.HasPrefix(rs[len(rs)-1], "Hi") {
			lockedAt = period
		}
	}
	t.Logf("calls after each 6-minute idle period: %s", strings.Join(periods, " "))
	var stayed []string
	if lockedAt > 0 {
		for i := 0; i < 6; i++ { // no further idle period: does it get back in?
			stayed = append(stayed, string(Call(helo)))
			time.Sleep(250 * time.Millisecond)
		}
		t.Logf("locked out after idle period %d; 6 more calls over 1.5 s: %q", lockedAt, stayed)
	}

	// Recovery control: the other sockets go away.
	stopGrabbers()
	for _, c := range held {
		c.Close()
	}
	held = nil
	time.Sleep(500 * time.Millisecond)
	var after []string
	for i := 0; i < 5; i++ {
		after = append(after, string(Call(helo)))
		time.Sleep(300 * time.Millisecond)
	}
	t.Logf("after the other sockets close, 5 calls: %q", after)

	servedAfter := 0
	for _, r := range stayed {
		if strings.HasPrefix(r, "Hi") {
			servedAfter++
		}
	}
	if lockedAt > 0 {
		t.Fatalf("a connected client lost the RPC service after its idle redial %d (%d of %d later calls served): the redial closed its working connection for one the node did not serve", lockedAt, servedAfter, len(stayed))
	}
}
