package serverrpc

import (
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
)

// emptyRPCTable waits until no connection holds a slot and empties the table
// again when the test ends.
func emptyRPCTable(t *testing.T) {
	t.Helper()
	if !waitSlots(0, 5*time.Second) {
		t.Fatalf("RPC slots in use: %d", rpcSlotsInUse())
	}
	t.Cleanup(func() {
		rpcTableMu.Lock()
		clear(rpcTable)
		rpcTableMu.Unlock()
	})
}

// pipeCodec is a codec over one end of a pipe; the other end is returned.
func pipeCodec(t *testing.T) (*limitedCodec, net.Conn) {
	t.Helper()
	server, client := net.Pipe()
	t.Cleanup(func() { server.Close(); client.Close() })
	return newLimitedCodec(server), client
}

func TestRPCSlotAcquireReleaseBounded(t *testing.T) {
	emptyRPCTable(t)
	now := time.Now()
	var cs []*limitedCodec
	for i := 0; i < common.MaxConcurrentRPCConnections; i++ {
		c, _ := pipeCodec(t)
		if !admitRPCConn(c, now) {
			t.Fatalf("acquire %d/%d should succeed", i+1, common.MaxConcurrentRPCConnections)
		}
		cs = append(cs, c)
	}
	extra, _ := pipeCodec(t)
	if admitRPCConn(extra, now) {
		t.Fatal("acquire beyond cap must fail")
	}
	if n := rpcSlotsInUse(); n != int64(common.MaxConcurrentRPCConnections) {
		t.Fatalf("slots = %d, want %d (a refused admission takes none)", n, common.MaxConcurrentRPCConnections)
	}
	releaseRPCSlot(cs[0])
	releaseRPCSlot(cs[0]) // by identity: a second release frees nothing
	if n := rpcSlotsInUse(); n != int64(common.MaxConcurrentRPCConnections-1) {
		t.Fatalf("slots = %d after one release, want %d", n, common.MaxConcurrentRPCConnections-1)
	}
	if !admitRPCConn(extra, now) {
		t.Fatal("acquire after release should succeed")
	}
}

// TestRPCSlotConcurrentNeverExceedsCap runs many racing admissions and
// releases and asserts the number of simultaneously held slots never exceeds
// the cap, and the table ends empty.
func TestRPCSlotConcurrentNeverExceedsCap(t *testing.T) {
	emptyRPCTable(t)
	now := time.Now()
	var live, maxLive int64
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := 0; i < 500; i++ {
		c, _ := pipeCodec(t)
		wg.Add(1)
		go func() {
			defer wg.Done()
			if admitRPCConn(c, now) {
				n := atomic.AddInt64(&live, 1)
				mu.Lock()
				maxLive = max(maxLive, n)
				mu.Unlock()
				atomic.AddInt64(&live, -1)
				releaseRPCSlot(c)
			}
		}()
	}
	wg.Wait()
	if maxLive > int64(common.MaxConcurrentRPCConnections) {
		t.Fatalf("held %d slots simultaneously, cap is %d", maxLive, common.MaxConcurrentRPCConnections)
	}
	if n := rpcSlotsInUse(); n != 0 {
		t.Fatalf("slots leaked: %d", n)
	}
}

// TestEvictionSkipsBusyAndRecentConnections (HOSTSUPPLY-04): at the cap a new
// connection evicts only a connection with no request in flight that was never
// used rpcEvictUnusedAfter after accept or is idle rpcEvictIdleAfter since its
// last reply - the longest idle of those; otherwise it is refused.
func TestEvictionSkipsBusyAndRecentConnections(t *testing.T) {
	emptyRPCTable(t)
	now := time.Now()
	type entry struct {
		c      *limitedCodec
		client net.Conn
	}
	var es []entry
	rpcTableMu.Lock()
	for i := 0; i < common.MaxConcurrentRPCConnections; i++ {
		c, client := pipeCodec(t)
		accepted := now.Add(-time.Hour)
		switch i % 3 {
		case 0: // busy: a request in flight, however old
			c.lastReply.Store(now.Add(-time.Hour).UnixNano())
			c.slots <- struct{}{}
		case 1: // used, idle less than rpcEvictIdleAfter
			c.lastReply.Store(now.Add(-rpcEvictIdleAfter + time.Second).UnixNano())
		case 2: // never used, accepted less than rpcEvictUnusedAfter ago
			accepted = now.Add(-rpcEvictUnusedAfter.get() + time.Second)
		}
		rpcTable[c] = accepted
		es = append(es, entry{c, client})
	}
	rpcTableMu.Unlock()
	closed := func(e entry) bool {
		_ = e.client.SetReadDeadline(time.Now().Add(10 * time.Millisecond))
		_, err := e.client.Read(make([]byte, 1))
		ne, timeout := err.(net.Error)
		return err != nil && !(timeout && ne.Timeout())
	}
	inTable := func(c *limitedCodec) bool {
		rpcTableMu.Lock()
		defer rpcTableMu.Unlock()
		_, ok := rpcTable[c]
		return ok
	}
	newc := func() *limitedCodec { c, _ := pipeCodec(t); return c }
	if admitRPCConn(newc(), now) {
		t.Fatal("a busy, recently used or young connection was evicted")
	}
	// Two become evictable: one never used past rpcEvictUnusedAfter, one idle
	// past rpcEvictIdleAfter - idle longer, so it goes first.
	unused, idle := es[2], es[1]
	rpcTableMu.Lock()
	rpcTable[unused.c] = now.Add(-rpcEvictUnusedAfter.get())
	rpcTableMu.Unlock()
	idle.c.lastReply.Store(now.Add(-rpcEvictIdleAfter - time.Minute).UnixNano())
	if !admitRPCConn(newc(), now) || inTable(idle.c) || !inTable(unused.c) || !closed(idle) {
		t.Fatal("the connection idle longest was not the one evicted")
	}
	if !admitRPCConn(newc(), now) || inTable(unused.c) || !closed(unused) {
		t.Fatal("a connection never used past rpcEvictUnusedAfter was not evicted")
	}
	if admitRPCConn(newc(), now) {
		t.Fatal("a third admission evicted a protected connection")
	}
	if n := rpcSlotsInUse(); n != int64(common.MaxConcurrentRPCConnections) {
		t.Fatalf("slots = %d, want the cap", n)
	}
	for _, e := range es {
		if e.c != idle.c && e.c != unused.c && closed(e) {
			t.Fatal("a protected connection was closed")
		}
	}
}
