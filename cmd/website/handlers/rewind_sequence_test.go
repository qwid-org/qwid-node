package handlers

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
)

// statStep is one STAT reply: the height and the rewind sequence.
type statStep struct {
	height  int64
	rewinds uint64
}

// scriptedStatNode answers STAT from steps (the last step repeats) and DETS
// with an unknown transaction.
func scriptedStatNode(t *testing.T, steps []statStep) func() []string {
	t.Helper()
	if len(steps) == 0 {
		t.Fatal("no STAT steps")
	}
	replies := make([][]byte, len(steps))
	for i, s := range steps {
		b, err := common.Marshal(struct {
			Height  int64  `json:"height"`
			Rewinds uint64 `json:"rewinds"`
		}{s.height, s.rewinds}, common.StatDBPrefix)
		if err != nil {
			t.Fatal(err)
		}
		replies[i] = b
	}
	var mu sync.Mutex
	var ops []string
	nStat := 0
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
				i := nStat
				if op == "STAT" && nStat+1 < len(replies) {
					nStat++
				}
				mu.Unlock()
				switch op {
				case "STAT":
					clientrpc.OutRPC <- replies[i]
				case "DETS":
					clientrpc.OutRPC <- []byte("TX")
				default:
					clientrpc.OutRPC <- []byte("Timeout")
				}
			case <-stop:
				return
			}
		}
	}()
	t.Cleanup(func() { close(stop) })
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), ops...)
	}
}

func pastWelcomeWindow() int64 {
	return m2TxHeight + common.MaxTransactionAgeBlocks + common.MaxForkRewindDepth + 1
}

// claimWelcomeUnknown pays eve once, keeps the claim on an ambiguous submit,
// then looks the transaction up for real.
func claimWelcomeUnknown(t *testing.T) (claimed string, builds *int) {
	t.Helper()
	e := newM2Env(t)
	m2Verified(t, "eve")
	e.submitErr = errors.New("Timeout")
	tryPayWelcome("eve")
	en := Users.GetEntry("eve")
	if !en.WelcomePaid || en.WelcomeTxHash == "" || en.WelcomeTxHeight != m2TxHeight {
		t.Fatalf("setup: %+v", en)
	}
	welcomeLookupFunc = lookupWelcomeTx
	saved := welcomeChainGuard
	welcomeChainGuard = func() error { return nil }
	t.Cleanup(func() { welcomeChainGuard = saved })
	e.submitErr = nil
	return en.WelcomeTxHash, &e.builds
}

func repeatSteps(steps []statStep) []statStep {
	out := append([]statStep{}, steps...)
	return append(out, steps...)
}

// keepBoth requires the welcome claim to stay and the opening record to stay
// when the two STAT replies do not form one settled view.
func keepBoth(t *testing.T, steps []statStep) {
	t.Helper()
	claimed, builds := claimWelcomeUnknown(t)
	ops := scriptedStatNode(t, repeatSteps(steps))
	msg := tryPayWelcome("eve")
	en := Users.GetEntry("eve")
	if !en.WelcomePaid || en.WelcomeTxHash != claimed {
		t.Fatalf("claim released: %+v (message %q)", en, msg)
	}
	if *builds != 1 {
		t.Fatalf("paid again: builds=%d", *builds)
	}
	if got := strings.Join(ops(), ","); got != "STAT,DETS,STAT" {
		t.Fatalf("welcome reads %q, want STAT,DETS,STAT", got)
	}

	const openHash = "abababababababababababababababababababababababababababababababab"
	if err := Users.RecordOpening("eve", openHash, m2TxHeight); err != nil {
		t.Fatal(err)
	}
	got, err := pendingOpening("eve")
	if err == nil {
		t.Fatalf("opening treated as settled (hash %q); the record would be sent again", got)
	}
	if hash, height := Users.OpeningOf("eve"); hash != openHash || height != m2TxHeight {
		t.Fatalf("opening record %s at %d", hash, height)
	}
	if got := strings.Join(ops(), ","); got != "STAT,DETS,STAT,STAT,DETS,STAT" {
		t.Fatalf("reads %q", got)
	}
}

func TestWelcomeKeptWhenRewindSequenceChanges(t *testing.T) {
	h := pastWelcomeWindow()
	keepBoth(t, []statStep{{h, 4}, {h, 6}})
}

func TestWelcomeKeptWhenRewindSequenceOdd(t *testing.T) {
	h := pastWelcomeWindow()
	keepBoth(t, []statStep{{h, 5}, {h, 5}})
}

func TestWelcomeKeptWhenHeightFalls(t *testing.T) {
	h := pastWelcomeWindow()
	keepBoth(t, []statStep{{h, 4}, {h - 1, 4}})
}

func TestWelcomeReleasedWhenRewindSequenceStable(t *testing.T) {
	h := pastWelcomeWindow()
	claimed, builds := claimWelcomeUnknown(t)
	ops := scriptedStatNode(t, []statStep{{h, 4}, {h, 4}})
	tryPayWelcome("eve")
	if got := strings.Join(ops(), ","); got != "STAT,DETS,STAT" {
		t.Fatalf("reads %q, want STAT,DETS,STAT", got)
	}
	en := Users.GetEntry("eve")
	if en.WelcomeTxHash == claimed {
		t.Fatalf("claim kept though the sequence did not change: %+v", en)
	}
	if *builds != 2 {
		t.Fatalf("builds=%d, want the replacement payment", *builds)
	}

	const openHash = "abababababababababababababababababababababababababababababababab"
	if err := Users.RecordOpening("eve", openHash, m2TxHeight); err != nil {
		t.Fatal(err)
	}
	// A second node would be needed if the first goroutine were still the only
	// reader; the same script repeats its last STAT, which is the stable pair.
	got, err := pendingOpening("eve")
	if err != nil || got != "" {
		t.Fatalf("opening still pending: %q %v", got, err)
	}
}
