package clientrpc

import (
	"bytes"
	"errors"
	"net"
	"net/rpc"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
)

// tagNode is a node's RPC server that answers CHTG with a tag the test can
// change (the node restarted on another genesis), "ok" to anything else, and
// records every request it receives.
type tagNode struct {
	mu    sync.Mutex
	tag   [32]byte
	id    int16
	chtg  int
	lines [][]byte
}

type tagNodeRPC struct{ n *tagNode }

func (r *tagNodeRPC) Send(line []byte, reply *[]byte) error {
	r.n.mu.Lock()
	defer r.n.mu.Unlock()
	if bytes.Equal(line, common.BytesToLenAndBytes([]byte("CHTGID"))) {
		r.n.chtg++
		*reply = append(r.n.tag[:], common.GetByteInt16(r.n.id)...)
		return nil
	}
	if bytes.Equal(line, heloProbe) {
		*reply = []byte("Hi0")
		return nil
	}
	r.n.lines = append(r.n.lines, append([]byte(nil), line...))
	*reply = []byte("ok")
	return nil
}

func (n *tagNode) setTag(t [32]byte) { n.mu.Lock(); n.tag = t; n.mu.Unlock() }
func (n *tagNode) fetches() int      { n.mu.Lock(); defer n.mu.Unlock(); return n.chtg }
func (n *tagNode) received() int     { n.mu.Lock(); defer n.mu.Unlock(); return len(n.lines) }

func startTagNode(t *testing.T, tag [32]byte) (*tagNode, string) {
	t.Helper()
	n := &tagNode{tag: tag, id: 23}
	srv := rpc.NewServer()
	if err := srv.RegisterName("Listener", &tagNodeRPC{n}); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go srv.ServeConn(c)
		}
	}()
	return n, ln.Addr().String()
}

// captureWarnings records what the guard logs, for one test.
func captureWarnings(t *testing.T) *[]string {
	t.Helper()
	var mu sync.Mutex
	var got []string
	saved := logGuard
	logGuard = func(s string) { mu.Lock(); got = append(got, s); mu.Unlock() }
	t.Cleanup(func() { logGuard = saved })
	return &got
}

var (
	tagA = [32]byte{0xA1}
	tagB = [32]byte{0xB2}
)

// The tag is fetched at start and again after every reconnect. At start (no
// tag yet) whatever the node answers is adopted; a node that answers another
// tag after a reconnect is never followed: signing refuses until a restart,
// with one WARNING per redial.
func TestTagRefreshedAfterRedial(t *testing.T) {
	resetClient(t)
	resetTagGuardForTest(t)
	warnings := captureWarnings(t)
	common.ClearChainTagForTest(t)
	node, addr := startTagNode(t, tagA)
	if err := connectDirect(addr); err != nil {
		t.Fatal(err)
	}

	// Start: adopted.
	if err := EnsureChainTag(); err != nil {
		t.Fatalf("start: %v", err)
	}
	if got, err := common.ChainTag(); err != nil || got != tagA {
		t.Fatalf("process tag %x, %v; want %x", got, err, tagA)
	}
	fetches := node.fetches()

	// No reconnect: the held tag stands, nothing is asked.
	if err := EnsureChainTag(); err != nil {
		t.Fatal(err)
	}
	if node.fetches() != fetches {
		t.Fatalf("refetched without a reconnect")
	}

	// A redial after idle (AUD-M8): the tag is asked again; same network.
	base := time.Now()
	nowFunc = func() time.Time { return base.Add(idleRedialAfter + time.Minute) }
	if string(Call([]byte("x"))) != "ok" {
		t.Fatal("call after idle failed")
	}
	if err := EnsureChainTag(); err != nil {
		t.Fatalf("same tag after a redial: %v", err)
	}
	if node.fetches() != fetches+1 {
		t.Fatalf("fetches %d after a redial, want %d", node.fetches(), fetches+1)
	}
	if len(*warnings) != 0 {
		t.Fatalf("warned for the same tag: %q", *warnings)
	}

	// The node restarts on another genesis; the next redial finds it.
	node.setTag(tagB)
	nowFunc = func() time.Time { return base.Add(2 * (idleRedialAfter + time.Minute)) }
	Call([]byte("x"))
	err := EnsureChainTag()
	if err == nil {
		t.Fatal("a node answering another network's tag was accepted mid-run")
	}
	if !errors.Is(err, ErrNodeOnAnotherNetwork) || !strings.Contains(err.Error(), "restart") {
		t.Fatalf("refusal does not say what happened: %v", err)
	}
	if got, _ := common.ChainTag(); got != tagA {
		t.Fatalf("process tag replaced by %x mid-run", got)
	}
	if len(*warnings) != 1 || !strings.HasPrefix((*warnings)[0], "WARNING:") {
		t.Fatalf("want one WARNING, got %q", *warnings)
	}

	// Until a restart: still refused, without asking and without logging again.
	fetches = node.fetches()
	if EnsureChainTag() == nil {
		t.Fatal("refusal lifted without a restart")
	}
	if node.fetches() != fetches || len(*warnings) != 1 {
		t.Fatalf("fetches %d (want %d), warnings %q", node.fetches(), fetches, *warnings)
	}

	// A signed request is not even built: nothing reaches the node.
	before := node.received()
	if req := SignRequest(nil, []byte("PEND")); req != nil {
		t.Fatalf("signed request built while refused: %q", req)
	}
	if err := SubmitTransaction(SignRequest(nil, []byte("TRANxyz"))); err == nil ||
		!strings.Contains(err.Error(), "another network") || !NotSent(err) {
		t.Fatalf("TRAN while refused: %v", err)
	}
	if NotSent(errors.New("Timeout")) || NotSent(nil) {
		t.Fatal("an ambiguous outcome taken for a definite non-send")
	}
	if node.received() != before {
		t.Fatalf("the node received %d requests while signing was refused", node.received()-before)
	}
	// Requests that carry no chain signature still go out.
	if req := SignRequest(nil, []byte("STAT")); req == nil {
		t.Fatal("STAT refused")
	}
}

// A process that cannot reach its node keeps running: the fetch returns at
// once with an error naming the node, and is tried again at the next attempt.
func TestEnsureChainTagNodeUnreachable(t *testing.T) {
	resetClient(t)
	resetTagGuardForTest(t)
	common.ClearChainTagForTest(t)
	disconnectDirect() // no node: no direct connection, nobody serving InRPC
	saved := tagFetchTimeout
	tagFetchTimeout = 100 * time.Millisecond
	t.Cleanup(func() { tagFetchTimeout = saved })

	err := EnsureChainTag()
	if err == nil || !strings.Contains(err.Error(), "network tag not known yet: node unreachable") {
		t.Fatalf("got %v", err)
	}
	if reply := Call(SignRequest(nil, []byte("ACCT"))); !strings.Contains(string(reply), "node unreachable") {
		t.Fatalf("refused request answered %q", reply)
	}

	// The node comes up: the next attempt fetches and adopts.
	node, addr := startTagNode(t, tagA)
	if err := connectDirect(addr); err != nil {
		t.Fatal(err)
	}
	if err := EnsureChainTag(); err != nil {
		t.Fatalf("after the node came up: %v", err)
	}
	if got, _ := common.ChainTag(); got != tagA || node.fetches() != 1 {
		t.Fatalf("tag %x after %d fetches", got, node.fetches())
	}
}

// resetTagGuardForTest forgets a mismatch and a pending refresh, for one test.
func resetTagGuardForTest(t *testing.T) {
	savedID := common.GetChainID()
	t.Cleanup(func() { common.SetChainID(savedID) })
	reset := func() {
		ExpectChainID(0)
		tagMismatch.Store(nil)
		tagStale.Store(false)
		lastRefusal.Store(nil)
	}
	reset()
	t.Cleanup(reset)
}

func TestNetworkIDFromNodeAndRedial(t *testing.T) {
	resetClient(t)
	resetTagGuardForTest(t)
	common.ClearChainTagForTest(t)
	captureWarnings(t)
	n, addr := startTagNode(t, tagA)
	n.mu.Lock()
	n.id = 1
	n.mu.Unlock()
	if err := connectDirect(addr); err != nil {
		t.Fatal(err)
	}
	if err := EnsureChainTag(); err != nil || common.GetChainID() != 1 {
		t.Fatalf("chain ID %d, err %v", common.GetChainID(), err)
	}
	// Even a reply repeating the held tag cannot change the ID.
	n.mu.Lock()
	n.id = 23
	n.mu.Unlock()
	markTagStale()
	if err := EnsureChainTag(); !errors.Is(err, ErrNodeOnAnotherNetwork) || common.GetChainID() != 1 {
		t.Fatalf("ID changed on redial: %d, err %v", common.GetChainID(), err)
	}
	if req := SignRequest(nil, []byte("TRAN")); req != nil {
		t.Fatal("signed request after a network mismatch")
	}
}

func TestNetworkReplyNeedsIDOrMatchingGenesis(t *testing.T) {
	resetTagGuardForTest(t)
	common.ClearChainTagForTest(t)
	for _, bad := range [][]byte{nil, tagA[:], append(tagA[:], 1), append(tagA[:], 0, 0),
		append(tagA[:], 255, 255), append(tagA[:], 1, 0, 0), append(make([]byte, 32), 1, 0)} {
		if _, _, err := networkFromReply(bad, false); err == nil {
			t.Fatalf("accepted malformed or incomplete identity %x", bad)
		}
	}
	if err := PinGenesis(tagA, 513); err != nil {
		t.Fatal(err)
	}
	tag, id, err := networkFromReply(tagA[:], true)
	if err != nil || tag != tagA || id != 513 || !tagStale.Load() {
		t.Fatalf("legacy reply with pinned genesis: tag %x, ID %d, err %v", tag, id, err)
	}
}

func TestExpectedChainIDRefusesAnotherNode(t *testing.T) {
	resetClient(t)
	resetTagGuardForTest(t)
	common.ClearChainTagForTest(t)
	captureWarnings(t)
	ExpectChainID(1)
	_, addr := startTagNode(t, tagA)
	if err := connectDirect(addr); err != nil {
		t.Fatal(err)
	}
	if err := EnsureChainTag(); !errors.Is(err, ErrNodeOnAnotherNetwork) {
		t.Fatalf("accepted the wrong network: %v", err)
	}
	if _, err := common.ChainTag(); err == nil {
		t.Fatal("published a tag with an unexpected ID")
	}
}
