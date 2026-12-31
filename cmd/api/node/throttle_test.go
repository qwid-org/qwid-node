package node

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/rpc/contractreply"
)

// Audit 2026-12-15 S9: the public routes reach the node through a bounded
// number of calls at once, so the indexer - which shares the RPC connection
// and its four in-flight requests - always has room.

type slowNode struct {
	Node
	gate    chan struct{}
	running atomic.Int32
	peak    atomic.Int32
}

func (s *slowNode) Tip() (Tip, error) {
	n := s.running.Add(1)
	for {
		p := s.peak.Load()
		if n <= p || s.peak.CompareAndSwap(p, n) {
			break
		}
	}
	<-s.gate
	s.running.Add(-1)
	return Tip{Height: 7}, nil
}

func TestThrottledBoundsConcurrentCalls(t *testing.T) {
	inner := &slowNode{gate: make(chan struct{})}
	pub := Throttled(inner, 2, 80*time.Millisecond)
	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := pub.Tip()
			errs <- err
		}()
	}
	time.Sleep(200 * time.Millisecond) // four of them gave up waiting
	// The indexer's own call goes straight to the node meanwhile.
	done := make(chan struct{})
	go func() { inner.Tip(); close(done) }()
	time.Sleep(50 * time.Millisecond)
	if got := inner.running.Load(); got != 3 {
		t.Fatalf("%d calls at the node, want the 2 public ones and the indexer's", got)
	}
	close(inner.gate)
	wg.Wait()
	<-done
	close(errs)
	busy, ok := 0, 0
	for err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, ErrNoAnswer):
			busy++
		default:
			t.Fatalf("unexpected error %v", err)
		}
	}
	if ok != 2 || busy != 4 {
		t.Fatalf("%d answered, %d refused as busy; want 2 and 4", ok, busy)
	}
	if p := inner.peak.Load(); p > 3 {
		t.Fatalf("%d calls ran at once", p)
	}
	// Slots are given back.
	inner.gate = make(chan struct{})
	close(inner.gate)
	if _, err := pub.Tip(); err != nil {
		t.Fatalf("after the burst: %v", err)
	}
}

// A busy node, an older node and a node fault are no verdict on a contract.
func TestParseContract(t *testing.T) {
	if _, err := parseContract(contractreply.SIMU, []byte("SIMU: "+contractreply.TooSlow+": more than 2s")); !errors.Is(err, ErrTooSlow) {
		t.Fatalf("a simulation out of time: %v", err)
	}
	// What a contract returns is no word of the node's.
	r := contractreply.Reply{Status: contractreply.Reverted, Data: []byte(contractreply.TooSlow)}
	if got, err := parseContract(contractreply.SIMU, r.Encode(contractreply.SIMU)); err != nil || got.Status != contractreply.Reverted {
		t.Fatalf("a contract that says it: %+v %v", got, err)
	}
	if _, err := parseContract(contractreply.CVEW, []byte(common.RPCViewBusyReply)); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	for _, text := range []string{"", "Timeout", "Invalid operation", "CVEW: local storage read failed", "internal error in CVEW"} {
		if _, err := parseContract(contractreply.CVEW, []byte(text)); !errors.Is(err, ErrNoAnswer) {
			t.Fatalf("%q: %v", text, err)
		}
	}
}
