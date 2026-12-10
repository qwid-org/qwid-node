package syncServices

import (
	"net"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/tcpip"
)

// Stage 3B task 6 (design section 5 item 4): what the sync service remembers
// about a peer handle carries the node id the handle belonged to; once the
// handle is another node's, the record is ignored and removed, and a recycle
// it asks for does nothing.

var (
	staleHandle   = [4]byte{240, 254, 0x7e, 0x01}
	staleSourceIP = [4]byte{198, 51, 100, 20}
)

func staleNodeID(n byte) common.Address {
	b := make([]byte, common.AddressLength)
	b[0], b[19] = 0xEE, n
	a, _ := common.BytesToAddress(b)
	return a
}

// handleOfA gives staleHandle to node A and returns A's ref; the returned
// function hands it to node B (same transport IP), as an eviction and reuse
// would.
func handleOfA(t *testing.T) (tcpip.PeerRef, func()) {
	t.Helper()
	restoreA := tcpip.AssignHandleForTest(staleHandle, staleNodeID(1), staleSourceIP)
	ref := tcpip.RefOf(staleHandle)
	if ref.Stale() {
		t.Fatal("A's ref is stale while A holds the handle")
	}
	toB := func() {
		restoreA()
		restoreB := tcpip.AssignHandleForTest(staleHandle, staleNodeID(2), staleSourceIP)
		t.Cleanup(restoreB)
		if !ref.Stale() {
			t.Fatal("A's ref is not stale after the handle went to B")
		}
	}
	t.Cleanup(restoreA)
	return ref, toB
}

func TestFallbackEntryOfEvictedHandleRemoved(t *testing.T) {
	withFreshMissingTx(t)
	transactionServices.ClearExpectedTxBodies()
	t.Cleanup(transactionServices.ClearExpectedTxBodies)
	ref, toB := handleOfA(t)
	hs := bogusHashes(2, 0xD6)
	header := hs[0]
	if !transactionServices.ExpectFallbackBodies(staleHandle, header, transactionServices.FallbackTip{Height: 70}, 1, hs) {
		t.Fatal("slot refused")
	}
	missing := [][]byte{hs[0].GetBytes(), hs[1].GetBytes()}
	if due, _, _ := dueFallbackRequests(ref, header, missing, time.Now()); len(due) != 2 {
		t.Fatalf("%d due, want 2", len(due))
	}
	if !fallbackRequestPending(staleHandle) {
		t.Fatal("A's fallback request is not pending while A holds the handle")
	}
	// B takes the handle; the slot (per source IP, the same one) still
	// serves the header - only the owner tells the entry is A's.
	toB()
	if pendingBodyRequestCount() != 0 {
		t.Fatalf("A's stale fallback request still counted: %d", pendingBodyRequestCount())
	}
	if fallbackRequestPending(staleHandle) {
		t.Fatal("A's fallback request throttles B, the handle's new owner")
	}
	missingTxMutex.Lock()
	_, still := fallbackMissing[staleHandle]
	missingTxMutex.Unlock()
	if still {
		t.Fatal("A's stale fallback request was not removed")
	}
	// A request made for A's stale ref leaves nothing behind either.
	if due, _, recycle := dueFallbackRequests(ref, header, missing, time.Now()); len(due) != 0 || recycle {
		t.Fatalf("a stale ref's fallback request is due: %d hashes, recycle %v", len(due), recycle)
	}
	missingTxMutex.Lock()
	_, still = fallbackMissing[staleHandle]
	missingTxMutex.Unlock()
	if still {
		t.Fatal("a stale ref's fallback request left an entry under B's handle")
	}
}

func TestBodyRequestRecycleUsesCapturedOwner(t *testing.T) {
	ref, toB := handleOfA(t)
	toB()
	// B's transaction-topic link under the reused handle.
	near, far := net.Pipe()
	t.Cleanup(func() { near.Close(); far.Close() })
	remove := tcpip.ConnectForTest(tcpip.TransactionTopic, staleHandle, near)
	t.Cleanup(remove)
	saved := tcpip.ChanPeer
	ch := make(chan []byte, 16)
	tcpip.ChanPeer = ch
	t.Cleanup(func() { tcpip.ChanPeer = saved })

	due := [][]byte{bogusHashes(1, 0xD7)[0].GetBytes()}
	sendBodyRequests(ref, due, nil, true, 10)

	if !tcpip.HasConnection(tcpip.TransactionTopic, staleHandle) {
		t.Fatal("a recycle for A's stale ref removed B's transaction-topic link")
	}
	select {
	case m := <-ch:
		t.Fatalf("a recycle for A's stale ref asked discovery to re-dial %v", m)
	case <-time.After(20 * time.Millisecond):
	}
}
