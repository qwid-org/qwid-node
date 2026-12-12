package handlers

import (
	"errors"
	"sync"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
)

// The welcome lookup reads the node's height before it asks where the
// transaction is. A height read after the status can be from a later chain.
func TestLookupWelcomeReadsHeightBeforeStatus(t *testing.T) {
	saved := welcomeChainGuard
	welcomeChainGuard = func() error { return nil }
	t.Cleanup(func() { welcomeChainGuard = saved })

	ops := welcomeNode(t, 50)
	var h common.Hash
	h[0] = 1
	if _, _, err := lookupWelcomeTx(h); err != nil {
		t.Fatal(err)
	}
	got := ops()
	statAt, detsAt := -1, -1
	for i, op := range got {
		if op == "STAT" && statAt < 0 {
			statAt = i
		}
		if op == "DETS" && detsAt < 0 {
			detsAt = i
		}
	}
	if statAt < 0 || detsAt < 0 || statAt > detsAt {
		t.Fatalf("calls %v: STAT (height) must be read before DETS (status)", got)
	}
}

// statReply is a STAT payload whose height field is height.
func statReply(t *testing.T, height int64) []byte {
	t.Helper()
	st, err := common.Marshal(struct {
		Height int64 `json:"height"`
	}{height}, common.StatDBPrefix)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// detsStatus is a DETS payload. An empty location is the bare "TX" of a
// transaction the node does not hold; any other location is reported.
func detsStatus(loc string) []byte {
	if loc == "" {
		return []byte("TX")
	}
	reply := append([]byte("TX"), byte(len(loc)))
	return append(reply, loc...)
}

// changingWelcomeNode answers the first RPC from the state before a restore
// of kept blocks (transaction unknown, height still inside the window) and
// every later RPC from the state after it (transaction confirmed, height
// past the window). It records the operations in order.
func changingWelcomeNode(t *testing.T, low, high int64) func() []string {
	t.Helper()
	lowStat, highStat := statReply(t, low), statReply(t, high)
	var mu sync.Mutex
	var ops []string
	n := 0
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case msg := <-clientrpc.InRPC:
				line, _, _ := common.BytesWithLenToBytes(msg)
				op := ""
				if len(line) >= 4 {
					op = string(line[:4])
				}
				mu.Lock()
				ops = append(ops, op)
				first := n == 0
				n++
				mu.Unlock()
				switch op {
				case "STAT":
					if first {
						clientrpc.OutRPC <- lowStat
					} else {
						clientrpc.OutRPC <- highStat
					}
				case "DETS":
					if first {
						clientrpc.OutRPC <- detsStatus("")
					} else {
						clientrpc.OutRPC <- detsStatus("confirmed_db")
					}
				default:
					clientrpc.OutRPC <- []byte("Timeout")
				}
			case <-stop:
				return
			}
		}
	}()
	t.Cleanup(func() { close(stop) })
	return func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), ops...) }
}

// Kept blocks can return between two reads. The height is taken first, while
// the transaction is still unknown and the chain is inside the window; the
// status read then sees it confirmed. The claim must stay. Reading the
// status first would see "unknown" and then a height already past the window,
// and would release the claim.
func TestReconcileWelcomeKeepsClaimWhenChainMovesBetweenReads(t *testing.T) {
	e := newM2Env(t)
	m2Verified(t, "eve")
	e.submitErr = errors.New("Timeout")
	tryPayWelcome("eve")
	claimed := Users.GetEntry("eve")
	if !claimed.WelcomePaid || claimed.WelcomeTxHash == "" || claimed.WelcomeTxHeight != m2TxHeight {
		t.Fatalf("setup: %+v", claimed)
	}

	welcomeLookupFunc = lookupWelcomeTx
	saved := welcomeChainGuard
	welcomeChainGuard = func() error { return nil }
	t.Cleanup(func() { welcomeChainGuard = saved })

	low := claimed.WelcomeTxHeight + common.MaxTransactionAgeBlocks + common.MaxForkRewindDepth
	ops := changingWelcomeNode(t, low, low+1)
	msg := tryPayWelcome("eve")
	if len(ops()) != 3 {
		t.Fatalf("reads %v, want the height, the status and the height again", ops())
	}
	en := Users.GetEntry("eve")
	if !en.WelcomePaid || en.WelcomeTxHash != claimed.WelcomeTxHash {
		t.Fatalf("claim released across a restore of kept blocks: %+v (message %q)", en, msg)
	}
	if e.builds != 1 || e.submits != 1 {
		t.Fatalf("paid again: builds=%d submits=%d", e.builds, e.submits)
	}
}
