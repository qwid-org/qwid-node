package handlers

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
)

// Stage 2A fix round 1: a TRAN the client refused to build ("request not
// sent: ...") was definitely not sent - the claim and the reservation are
// given back at once, as after an explicit rejection.
func TestWelcomeNotSentReleasesClaim(t *testing.T) {
	e := newM2Env(t)
	m2Verified(t, "eve")
	e.submitErr = errors.New(clientrpc.RequestNotSentPrefix + "network tag not known yet: node unreachable")
	tryPayWelcome("eve")
	en := Users.GetEntry("eve")
	if en.WelcomePaid || en.WelcomeTxHash != "" {
		t.Fatalf("claim kept although nothing was sent: %+v", en)
	}
	if faucetPaid() != 0 {
		t.Fatalf("reservation kept although nothing was sent: %d", faucetPaid())
	}
}

// welcomeNode answers DETS for an unknown transaction and a STAT height far
// past every window - what another network's node would say about our
// welcome transaction - and counts the requests.
func welcomeNode(t *testing.T, height int64) func() []string {
	t.Helper()
	st, err := common.Marshal(struct {
		Height int64 `json:"height"`
	}{height}, common.StatDBPrefix)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var ops []string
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
				mu.Unlock()
				switch op {
				case "DETS":
					clientrpc.OutRPC <- []byte("TX")
				case "STAT":
					clientrpc.OutRPC <- st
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

// No claim is released from DETS/STAT answers while the ChainTag guard
// refuses - before the reads, or after them (a reconnection during the reads
// may have reached a node of another network).
func TestWelcomeReconcileRefusedOffNetwork(t *testing.T) {
	moved := fmt.Errorf("%w (test)", clientrpc.ErrNodeOnAnotherNetwork)
	for name, refuseFrom := range map[string]int{"before the reads": 1, "after the reads": 2} {
		t.Run(name, func(t *testing.T) {
			e := newM2Env(t)
			m2Verified(t, "eve")
			e.submitErr = errors.New("Timeout")
			tryPayWelcome("eve")
			claimed := Users.GetEntry("eve").WelcomeTxHash

			welcomeLookupFunc = lookupWelcomeTx // the real lookup, over the stub node
			ops := welcomeNode(t, m2TxHeight+common.MaxTransactionAgeBlocks+common.MaxForkRewindDepth+1000)
			calls := 0
			saved := welcomeChainGuard
			welcomeChainGuard = func() error {
				calls++
				if calls >= refuseFrom {
					return moved
				}
				return nil
			}
			t.Cleanup(func() { welcomeChainGuard = saved })

			e.submitErr = nil
			tryPayWelcome("eve")
			en := Users.GetEntry("eve")
			if !en.WelcomePaid || en.WelcomeTxHash != claimed {
				t.Fatalf("claim changed from another network's answers: %+v", en)
			}
			if e.builds != 1 || e.submits != 1 {
				t.Fatalf("paid again: builds=%d submits=%d", e.builds, e.submits)
			}
			if refuseFrom == 1 && len(ops()) != 0 {
				t.Fatalf("asked the node while refused: %q", ops())
			}
		})
	}
}
