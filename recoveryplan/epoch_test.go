package recoveryplan

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/wallet"
)

const (
	win    = common.RecoveryBindWindowBlocks
	expiry = common.RecoveryBindExpiryBlocks
	delay  = common.RecoveryBindDelayBlocks
)

// epochNode answers what recoveryplan asks a node during a recovery (KEYS-12):
// the identity's commitment and bind epoch in RBND, and the binds stored.
type epochNode struct {
	tip     int64
	id      common.Address
	acct    BindState // the identity's fields: Commit, PendingAt, epoch
	binds   map[[32]byte]int64
	sent    []string
	oldNode bool // an RBND from before KEYS-12: no identity, no epoch
}

func newEpochNode(id, c common.Address) *epochNode {
	return &epochNode{id: id, acct: BindState{Commit: hex.EncodeToString(c.GetBytes())}, binds: map[[32]byte]int64{}}
}

// epoch makes the epoch of c start at block start.
func (n *epochNode) epoch(c common.Address, start int64) {
	n.acct.EpochCommit = hex.EncodeToString(c.GetBytes())
	n.acct.EpochStart, n.acct.WindowEnd, n.acct.NextEpochAt = start, start+win, start+win+expiry
}

func (n *epochNode) call(op string, data []byte) []byte {
	switch op {
	case "STAT":
		out, _ := common.Marshal(map[string]int64{"height": n.tip}, common.StatDBPrefix)
		return out
	case "PUBA":
		return []byte(`{"addresses":[]}`)
	case "ACCT":
		return account.Account{Address: n.id.ByteValue, Balance: 1 << 50}.ReplyBytes()
	case "TRAN":
		n.sent = append(n.sent, string(data))
		return []byte("transaction sent")
	case "RBND":
		var key [32]byte
		copy(key[:], data)
		st := n.acct
		st.Identity = hex.EncodeToString(n.id.GetBytes())
		if h, ok := n.binds[key]; ok {
			st.Exists, st.Height, st.ReadyAt, st.ExpiresAt = true, h, h+delay, h+expiry
			st.InWindow = st.EpochCommit != "" && st.EpochStart <= h && h < st.WindowEnd
		}
		if n.oldNode {
			return []byte(fmt.Sprintf(`{"exists":%v,"readyAt":%d,"expiresAt":%d}`, st.Exists, st.ReadyAt, st.ExpiresAt))
		}
		out, _ := json.Marshal(st)
		return out
	}
	panic("unexpected operation " + op)
}

func TestBindVerdict(t *testing.T) {
	var c, other common.Address
	c.ByteValue[0], other.ByteValue[0] = 0xC0, 0xC1
	ch := hex.EncodeToString(c.GetBytes())
	running := BindState{Commit: ch, EpochCommit: ch, EpochStart: 1000, WindowEnd: 1000 + win, NextEpochAt: 1000 + win + expiry}
	with := func(f func(*BindState)) BindState { st := running; f(&st); return st }
	bound := func(h int64, in bool) BindState {
		return with(func(s *BindState) {
			s.Exists, s.Height, s.ReadyAt, s.ExpiresAt, s.InWindow = true, h, h+delay, h+expiry, in
		})
	}
	for _, tc := range []struct {
		name string
		st   BindState
		c    common.Address
		next int64
		want Verdict
	}{
		{"no epoch yet: a bind starts it", BindState{Commit: ch}, c, 500, BindSend},
		{"inside the running window", running, c, 1000 + win - 1, BindSend},
		{"window closed", running, c, 1000 + win, BindHold},
		{"last block before a new epoch", running, c, 1000 + win + expiry - 1, BindHold},
		{"a new epoch can start", running, c, 1000 + win + expiry, BindSend},
		{"the epoch of another commitment", with(func(s *BindState) { s.EpochCommit = hex.EncodeToString(other.GetBytes()) }), c, 1000 + win, BindSend},
		{"bind inside the window", bound(1000+win-1, true), c, 1000 + win + delay, BindCounts},
		{"bind inside the window, last block before it expires", bound(1000, true), c, 1000 + expiry, BindCounts},
		{"bind inside the window, expired but not yet pruned", bound(1000, true), c, 1000 + expiry + 1, BindHold},
		{"address opening, bind expired but not yet pruned", BindState{Exists: true, Height: 3, ExpiresAt: 3 + expiry}, common.Address{}, 4 + expiry, BindSend},
		{"bind outside the window", bound(1000+win, false), c, 1000 + win + delay, BindBurned},
		{"bind of another commitment's epoch", with(func(s *BindState) {
			*s = bound(1000, true)
			s.EpochCommit = hex.EncodeToString(other.GetBytes())
		}), c, 1500, BindBurned},
		{"commitment not in force", running, other, 1100, BindNotInForce},
		{"no commitment in force", BindState{PendingAt: 9000}, c, 1100, BindNotInForce},
		{"pending replaces it before a reveal", with(func(s *BindState) { s.PendingAt = 1100 + delay }), c, 1100, BindNotInForce},
		{"pending replaces it after a reveal", with(func(s *BindState) { s.PendingAt = 1100 + delay + 1 }), c, 1100, BindSend},
		{"pending replaces it before the bind matures", with(func(s *BindState) { *s = bound(1100, true); s.PendingAt = 1100 + delay }), c, 1200, BindNotInForce},
		{"address opening, no bind", BindState{}, common.Address{}, 5, BindSend},
		{"address opening, bind on chain", BindState{Exists: true, Height: 3, ExpiresAt: 3 + expiry}, common.Address{}, 5, BindCounts},
	} {
		if got := tc.st.Verdict(tc.c, tc.next); got != tc.want {
			t.Errorf("%s: verdict %v, want %v", tc.name, got, tc.want)
		}
	}
}

// Point 5: a reveal whose bind lies outside its commitment's bind window is
// never sent, nor signed again - it would publish S for a reveal that never
// applies - and its signed body is wiped. A node that cannot report the window
// gets nothing either.
func TestRevealNeverSentOutsideItsWindow(t *testing.T) {
	var id, c common.Address
	id.ByteValue[0], c.ByteValue[0] = 0x1D, 0xC0
	run := func(bindAt int64, oldNode bool) (*epochNode, []byte, int, bool, error) {
		n := newEpochNode(id, c)
		n.epoch(c, 1000)
		n.oldNode = oldNode
		key := [32]byte{5}
		n.binds[key] = bindAt
		n.tip = bindAt + delay + 50
		resigns := 0
		body := []byte("signed reveal")
		s := &Submission{Identity: id, Commit: c, Bind: key, Height: bindAt + delay, Message: body,
			Price: 100, GasUsage: 1000, MaxPrice: common.MaxGasPrice, PricedAt: bindAt + delay,
			Resign: func(price, height int64) (string, []byte, error) {
				resigns++
				return "h", []byte("re-signed reveal"), nil
			}}
		s.Key.ByteValue[0] = 9
		pending, _, err := s.poll(n.call)
		return n, body, resigns, pending, err
	}
	n, body, resigns, pending, err := run(1000+win, false)
	if pending || err == nil || len(n.sent) != 0 || resigns != 0 || !bytes.Equal(body, make([]byte, len(body))) {
		t.Fatalf("bind outside the window: pending %v, err %v, sent %q, re-signed %d, body %q", pending, err, n.sent, resigns, body)
	}
	if !strings.Contains(err.Error(), "outside") {
		t.Fatalf("the refusal does not say why: %v", err)
	}
	if n, _, _, pending, err := run(1000+win, true); !pending || err != nil || len(n.sent) != 0 {
		t.Fatalf("a node without the window: pending %v, err %v, sent %q", pending, err, n.sent)
	}
	if n, _, _, pending, err := run(1000+win-1, false); !pending || err != nil || len(n.sent) != 1 {
		t.Fatalf("bind inside the window: pending %v, err %v, sent %q", pending, err, n.sent)
	}
}

// Point 1: no bind is planned while the commitment is still maturing; the
// refusal names the block it takes force at.
func TestPrepareRefusesAPendingCommitment(t *testing.T) {
	wl := wallet.NewTestRecoveryWallet(bytes.Repeat([]byte{7}, 64), bytes.Repeat([]byte{3}, common.PubKeyLength()))
	c0, _ := wl.RecoveryCommitmentAddress(0)
	n := newEpochNode(wl.MainAddress, common.Address{})
	n.acct.Commit, n.acct.PendingAt, n.tip = "", 5000, 100
	_, _, err := Prepare(wl, wallet.RegisteredKeys{HasSecondary: true, RecoveryPending: c0}, false, nil, n.call, 101)
	if !errors.Is(err, ErrCommitmentPending) || !strings.Contains(err.Error(), "block 5000") {
		t.Fatalf("a pending commitment was not refused with its block: %v", err)
	}
}

// Point 3 and review F7 (a): the bind is signed in advance at doubling
// prices, held until its block, sent at the next price every 3 blocks until
// RBND shows it, and never sent once it can no longer count.
func TestBindLadder(t *testing.T) {
	var id, c common.Address
	id.ByteValue[0], c.ByteValue[0] = 0x1D, 0xC0
	key := [32]byte{6}
	sign := func(price, height int64) ([]byte, error) { return []byte(fmt.Sprintf("bind%d@%d", price, height)), nil }
	ladder := func(n *epochNode, from int64) *BindLadder {
		t.Helper()
		l, err := SignBindLadder(id, c, key, from, 1000, 10, common.MaxGasPrice, 1000*70, sign)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	poll := func(n *epochNode, l *BindLadder, tip int64, wantPending bool, wantErr bool, wantSent string) {
		t.Helper()
		n.tip, n.sent = tip, nil
		pending, msg, err := l.Poll(n.call)
		last := ""
		if len(n.sent) > 0 {
			last = n.sent[len(n.sent)-1]
		}
		if pending != wantPending || (err != nil) != wantErr || last != wantSent {
			t.Fatalf("tip %d: pending %v, err %v, sent %q (%s); want %v, %v, %q", tip, pending, err, last, msg, wantPending, wantErr, wantSent)
		}
	}

	// No epoch yet: sent at once, the price doubling every 3 blocks up to
	// what the balance pays, until the bind is on chain.
	n := newEpochNode(id, c)
	l := ladder(n, 100)
	if fmt.Sprint(l.Prices) != "[10 20 40]" {
		t.Fatalf("prices %v", l.Prices)
	}
	// The pool counts the payer's pooled copies together (pending spend):
	// every copy must still fit beside the cheaper ones already sent.
	if short, err := SignBindLadder(id, c, key, 100, 1000, 10, common.MaxGasPrice, 1000*69, sign); err != nil || fmt.Sprint(short.Prices) != "[10 20]" {
		t.Fatalf("a balance of 69 fees: prices %v, err %v; want [10 20], whose sum it pays", short.Prices, err)
	}
	// Review L1: the budget - the user's total, or the balance if smaller -
	// bounds every copy together, and the preview gives that total.
	if prices, total := LadderPrices(1000, 10, common.MaxGasPrice, 1000*70); fmt.Sprint(prices) != "[10 20 40]" || total != 70_000 ||
		!strings.Contains(LadderCost(1000, prices, total), "at most 0.00070000 QWD") {
		t.Fatalf("ladder preview: prices %v, total %d, %q", prices, total, LadderCost(1000, prices, total))
	}
	if none, err := SignBindLadder(id, c, key, 100, 1000, 10, common.MaxGasPrice, 1000*9, sign); err == nil || none != nil {
		t.Fatal("a budget below one copy's fee signed a ladder")
	}
	poll(n, l, 100, true, false, "bind10@100")
	poll(n, l, 102, true, false, "bind10@100")
	poll(n, l, 103, true, false, "bind20@100")
	poll(n, l, 200, true, false, "bind40@100")
	n.binds[key] = 201
	n.epoch(c, 201)
	poll(n, l, 205, false, false, "")
	if l.Bodies != nil {
		t.Fatal("the signed copies outlived the bind")
	}

	// Window closed: held, unsent, until a new epoch can start.
	n = newEpochNode(id, c)
	n.epoch(c, 1000)
	l = ladder(n, 1000+win+expiry)
	if !strings.Contains(l.Plan(n.acct, 1300), fmt.Sprintf("block %d", 1000+win+expiry+win-1)) {
		t.Fatalf("the plan does not say until when to stay online: %s", l.Plan(n.acct, 1300))
	}
	poll(n, l, 1300, true, false, "")
	poll(n, l, 1000+win+expiry-2, true, false, "")
	poll(n, l, 1000+win+expiry-1, true, false, fmt.Sprintf("bind10@%d", 1000+win+expiry))

	// Signed for a window that closed before a block took it: never sent.
	n = newEpochNode(id, c)
	n.epoch(c, 1000)
	l = ladder(n, 1100)
	poll(n, l, 1000+win, false, true, "")

	// On chain outside the window: done, with the reason.
	n = newEpochNode(id, c)
	n.epoch(c, 1000)
	n.binds[key] = 1000 + win
	l = ladder(n, 1100)
	poll(n, l, 1000+win+5, false, true, "")
}

// RF-8: the ladder's price step counts blocks since its first poll, which a
// late first poll fixes above the window's start; a rewind of the node then
// made the step negative and Poll panicked (the CLI died, the web UI's poll
// failed until the height passed it again). The count is clamped at zero:
// the starting price.
func TestBindLadderSurvivesARewind(t *testing.T) {
	var id, c common.Address
	id.ByteValue[0], c.ByteValue[0] = 0x1D, 0xC0
	sign := func(price, height int64) ([]byte, error) { return []byte(fmt.Sprintf("bind%d@%d", price, height)), nil }
	l, err := SignBindLadder(id, c, [32]byte{6}, 100, 1000, 10, common.MaxGasPrice, 1000*70, sign)
	if err != nil {
		t.Fatal(err)
	}
	n := newEpochNode(id, c)
	for _, tip := range []int64{109, 104} { // first poll late, then the node rewinds
		n.tip, n.sent = tip, nil
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("tip %d: Poll panicked: %v", tip, r)
				}
			}()
			if pending, msg, err := l.Poll(n.call); !pending || err != nil || len(n.sent) == 0 || n.sent[len(n.sent)-1] != "bind10@100" {
				t.Fatalf("tip %d: pending %v, err %v, sent %q (%s); want the starting price sent", tip, pending, err, n.sent, msg)
			}
		}()
	}
}
