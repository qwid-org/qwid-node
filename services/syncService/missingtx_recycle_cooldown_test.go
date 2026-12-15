package syncServices

import (
	"net"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/tcpip"
)

// SYNC-RC1: the missing-tx watchdog re-dials a silent transaction-topic link
// once, then leaves the new link alone for missingTxRecycleCooldown - a
// recycle at every retry threw away the answer in flight on a slow uplink.

func TestTransactionLinkRecycledAtMostOncePerCooldown(t *testing.T) {
	addr := [4]byte{240, 254, 0x7e, 0x22}
	missingTxMutex.Lock()
	delete(ttRecycledAt, addr)
	missingTxMutex.Unlock()
	t.Cleanup(func() {
		missingTxMutex.Lock()
		delete(ttRecycledAt, addr)
		missingTxMutex.Unlock()
	})

	near, far := net.Pipe()
	t.Cleanup(func() { near.Close(); far.Close() })
	remove := tcpip.ConnectForTest(tcpip.TransactionTopic, addr, near)
	t.Cleanup(remove)

	saved := recycleTransactionLink
	recycles := 0
	recycleTransactionLink = func(tcpip.PeerRef) bool { recycles++; return recycles > 1 }
	t.Cleanup(func() { recycleTransactionLink = saved })

	ref := tcpip.RefOf(addr)
	due := [][]byte{bogusHashes(1, 0xD8)[0].GetBytes()}
	sendBodyRequests(ref, due, nil, true, 10)
	sendBodyRequests(ref, due, nil, true, 10)
	sendBodyRequests(ref, due, nil, true, 10)
	if recycles != 2 {
		t.Fatalf("attempted %d recycles, want one refused and one accepted", recycles)
	}

	now := time.Now()
	if ok, _ := mayRecycleTransactionLink(addr, now.Add(missingTxRecycleCooldown-time.Second)); ok {
		t.Fatal("a re-dial was allowed before the cooldown ended")
	}
	if ok, _ := mayRecycleTransactionLink(addr, now.Add(missingTxRecycleCooldown+time.Second)); !ok {
		t.Fatal("no re-dial allowed after the cooldown")
	}
	if ok, _ := mayRecycleTransactionLink([4]byte{240, 254, 0x7e, 0x23}, now); !ok {
		t.Fatal("one peer's cooldown held another peer's re-dial")
	}
	missingTxMutex.Lock()
	delete(ttRecycledAt, [4]byte{240, 254, 0x7e, 0x23})
	missingTxMutex.Unlock()
}
