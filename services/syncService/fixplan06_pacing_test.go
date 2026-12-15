package syncServices

import (
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/tcpip"
)

// R2-NETWORK-07 (fix plan 06): the bt requests for a full h+1 header are
// paced by one sender per destination, outside syncProcessMutex. Port of
// run 3's TestResearchR3FallbackHeaderHoldsSyncMutex and run 2's
// TestResearchR2ShHugeHashListHoldsSyncMutex.
func TestBodyRequestPacingOffSyncMutex(t *testing.T) {
	chain, k, _ := withBodyFetch(t)
	withSweepClocks(t)
	src := [4]byte{203, 0, 113, 98}
	forgetHeaderRequests(src)
	t.Cleanup(func() { forgetHeaderRequests(src) })
	c, s := net.Pipe()
	go func() { _, _ = io.Copy(io.Discard, c) }()
	remove := tcpip.ConnectForTest(tcpip.TransactionTopic, src, s)
	t.Cleanup(func() { remove(); c.Close() })

	type sent struct {
		to [4]byte
		n  int
		at time.Time
	}
	var mu sync.Mutex
	var sends []sent
	inFlight, overlap := 0, false
	saved := sendGT
	sendGT = func(ip [4]byte, hashes [][]byte, pre string) {
		mu.Lock()
		inFlight++
		overlap = overlap || inFlight > 1
		sends = append(sends, sent{ip, len(hashes), time.Now()})
		mu.Unlock()
		time.Sleep(5 * time.Millisecond)
		mu.Lock()
		inFlight--
		mu.Unlock()
	}
	t.Cleanup(func() { waitPacerIdle(); sendGT = saved })

	n := int(common.MaxTransactionsPerBlock)
	hdr := fallbackOnlyBlock(t, k, chain[60], bogusHashes(n, 0x72))
	recordHeaderRequest(src, 60, 70)
	start := time.Now()
	OnMessage(src, shMessage(heightsFrom(60, 2), []blocks.Block{chain[60], hdr}))
	// Pacing inside the handler would hold it for every interval between the
	// requests (1.8 s for a full header). One interval was the bound before: a
	// loaded machine under the race detector took 246 ms without pacing anything.
	chunks := (n + common.MaxNumberTransactionInChunk - 1) / common.MaxNumberTransactionInChunk
	if elapsed, paced := time.Since(start), time.Duration(chunks-1)*bodyPaceInterval; elapsed >= paced {
		t.Fatalf("the sh handler took %s for a %d-hash h+1 header: it paces bt requests under syncProcessMutex", elapsed.Truncate(time.Millisecond), n)
	}
	pendingMissing(t, n, "the full h+1 header")
	waitPacerIdle()

	mu.Lock()
	defer mu.Unlock()
	if overlap {
		t.Fatal("two bt requests to one destination were in flight at once")
	}
	if want := (n + common.MaxNumberTransactionInChunk - 1) / common.MaxNumberTransactionInChunk; len(sends) != want {
		t.Fatalf("%d bt requests, want %d", len(sends), want)
	}
	total := 0
	for i, s := range sends {
		total += s.n
		if s.to != src {
			t.Fatalf("request %d went to %v, want %v", i, s.to, src)
		}
		if i > 0 && s.at.Sub(sends[i-1].at) < bodyPaceInterval {
			t.Fatalf("requests %d and %d only %s apart", i-1, i, s.at.Sub(sends[i-1].at))
		}
	}
	if total != n {
		t.Fatalf("%d hashes requested, want %d", total, n)
	}
}
