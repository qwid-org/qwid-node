package handlers

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
)

// statStep is one TIPS reply: the height and the rewind sequence, or, when
// raw is set, those bytes (an older node's answer).
type statStep struct {
	height  int64
	rewinds uint64
	raw     []byte
}

// scriptedDETS is the DETS reply scriptedStatNode gives: an unknown
// transaction unless a test sets another.
var scriptedDETS = []byte("TX")

// scriptedStatNode answers TIPS from steps (the last step repeats) and DETS
// with scriptedDETS.
func scriptedStatNode(t *testing.T, steps []statStep) func() []string {
	t.Helper()
	if len(steps) == 0 {
		t.Fatal("no TIPS steps")
	}
	replies := make([][]byte, len(steps))
	for i, s := range steps {
		replies[i] = s.raw
		if s.raw == nil {
			replies[i] = common.TipReply(s.rewinds, s.height)
		}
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
				if op == "TIPS" && nStat+1 < len(replies) {
					nStat++
				}
				mu.Unlock()
				switch op {
				case "TIPS":
					clientrpc.OutRPC <- replies[i]
				case "DETS":
					clientrpc.OutRPC <- scriptedDETS
				default:
					clientrpc.OutRPC <- []byte("Timeout")
				}
			case <-stop:
				return
			}
		}
	}()
	t.Cleanup(func() { stop <- struct{}{} })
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
// when the TIPS replies do not form one settled view; each lookup makes the
// reads in want.
func keepBoth(t *testing.T, steps []statStep, want string) {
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
	if got := strings.Join(ops(), ","); got != want {
		t.Fatalf("welcome reads %q, want %s", got, want)
	}

	const openHash = "abababababababababababababababababababababababababababababababab"
	if err := recordOpening("eve", openHash, m2TxHeight); err != nil {
		t.Fatal(err)
	}
	got, err := pendingOpening("eve")
	if err == nil {
		t.Fatalf("opening treated as settled (hash %q); the record would be sent again", got)
	}
	if hash, height := Users.OpeningOf("eve"); hash != openHash || height != m2TxHeight {
		t.Fatalf("opening record %s at %d", hash, height)
	}
	if got := strings.Join(ops(), ","); got != want+","+want {
		t.Fatalf("reads %q", got)
	}
}

func TestWelcomeKeptWhenRewindSequenceChanges(t *testing.T) {
	h := pastWelcomeWindow()
	keepBoth(t, []statStep{{height: h, rewinds: 4}, {height: h, rewinds: 6}}, "TIPS,DETS,TIPS")
}

func TestWelcomeKeptWhenRewindSequenceOdd(t *testing.T) {
	h := pastWelcomeWindow()
	keepBoth(t, []statStep{{height: h, rewinds: 5}, {height: h, rewinds: 5}}, "TIPS")
}

func TestWelcomeKeptWhenHeightFalls(t *testing.T) {
	h := pastWelcomeWindow()
	keepBoth(t, []statStep{{height: h, rewinds: 4}, {height: h - 1, rewinds: 4}}, "TIPS,DETS,TIPS")
}

// A DETS reply that is not exactly a bare "TX" or a whole location is no
// answer: the claim and the opening record stay, however old the claim.
func TestWelcomeKeptOnMalformedDETS(t *testing.T) {
	h := pastWelcomeWindow()
	for _, r := range []string{"TX\x00", "TX\x05", "TX\x0cconfirmed", "Timeout"} {
		t.Run(fmt.Sprintf("%q", r), func(t *testing.T) {
			scriptedDETS = []byte(r)
			t.Cleanup(func() { scriptedDETS = []byte("TX") })
			keepBoth(t, []statStep{{height: h, rewinds: 4}}, "TIPS,DETS")
		})
	}
}

// An upgraded website beside an older node: TIPS is an unknown operation
// there, so the claim and the opening record stay and nothing is sent.
func TestWelcomeKeptBesideNodeWithoutTIPS(t *testing.T) {
	keepBoth(t, []statStep{{raw: []byte("Invalid operation")}}, "TIPS")
}

func TestWelcomeReleasedWhenRewindSequenceStable(t *testing.T) {
	h := pastWelcomeWindow()
	claimed, builds := claimWelcomeUnknown(t)
	ops := scriptedStatNode(t, []statStep{{height: h, rewinds: 4}, {height: h, rewinds: 4}})
	tryPayWelcome("eve")
	if got := strings.Join(ops(), ","); got != "TIPS,DETS,TIPS" {
		t.Fatalf("reads %q, want TIPS,DETS,TIPS", got)
	}
	en := Users.GetEntry("eve")
	if en.WelcomeTxHash == claimed {
		t.Fatalf("claim kept though the sequence did not change: %+v", en)
	}
	if *builds != 2 {
		t.Fatalf("builds=%d, want the replacement payment", *builds)
	}

	const openHash = "abababababababababababababababababababababababababababababababab"
	if err := recordOpening("eve", openHash, m2TxHeight); err != nil {
		t.Fatal(err)
	}
	// A second node would be needed if the first goroutine were still the only
	// reader; the same script repeats its last TIPS, which is the stable pair.
	got, err := pendingOpening("eve")
	if err != nil || got != "" {
		t.Fatalf("opening still pending: %q %v", got, err)
	}
}
