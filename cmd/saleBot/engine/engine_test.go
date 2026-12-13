package engine

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/cmd/saleBot/eth"
	"github.com/qwid-org/qwid-node/cmd/saleBot/qwid"
	"github.com/qwid-org/qwid-node/cmd/saleBot/store"
	"github.com/qwid-org/qwid-node/common"
)

// ---- fakes ----

type fakeChain struct {
	intents   map[uint64][32]byte
	purchases []eth.Purchase
	finalized uint64
	status    map[uint64]uint8
	// finStatus overrides status at the finalized block, when set.
	finStatus map[uint64]uint8
	now       int64
	accepted  []uint64
	rejected  []uint64
	confirmed map[uint64][32]byte
	acceptErr error
	// acceptPanic: accept() is mined, then the bot crashes before storing it.
	acceptPanic bool
	// acceptDelay: seconds Ethereum time moves on while accept() waits for
	// its receipt.
	acceptDelay int64
}

func newChain() *fakeChain {
	return &fakeChain{intents: map[uint64][32]byte{}, finalized: 10, status: map[uint64]uint8{}, confirmed: map[uint64][32]byte{}, now: 10_000_000}
}

// add puts p in the next block and finalizes it.
func (c *fakeChain) add(p eth.Purchase) {
	c.finalized++
	p.Block = c.finalized
	c.purchases = append(c.purchases, p)
	c.status[p.ID] = eth.StatusPending
}

func (c *fakeChain) FinalizedPurchases(from, to uint64) ([]eth.Purchase, uint64, error) {
	end := to
	if c.finalized < end {
		end = c.finalized
	}
	if end < from {
		return nil, from - 1, nil
	}
	var out []eth.Purchase
	for _, p := range c.purchases {
		if p.Block >= from && p.Block <= end {
			out = append(out, p)
		}
	}
	return out, end, nil
}

func (c *fakeChain) Status(id uint64) (uint8, error) { return c.status[id], nil }
func (c *fakeChain) FinalizedStatus(id uint64) (uint8, error) {
	if st, ok := c.finStatus[id]; ok {
		return st, nil
	}
	return c.status[id], nil
}
func (c *fakeChain) Now() (int64, error) { return c.now, nil }

func (c *fakeChain) FinalizedIntent(id uint64) ([32]byte, error) { return c.intents[id], nil }
func (c *fakeChain) Accept(id uint64, intent [32]byte) error {
	c.now += c.acceptDelay
	if c.acceptErr != nil {
		return c.acceptErr
	}
	if c.status[id] != eth.StatusPending {
		return errors.New("BadStatus")
	}
	c.accepted = append(c.accepted, id)
	c.status[id] = eth.StatusAccepted
	c.intents[id] = intent
	if c.acceptPanic {
		panic("crash after accept() was mined")
	}
	return nil
}

func (c *fakeChain) Reject(id uint64) error {
	if c.status[id] != eth.StatusPending {
		return errors.New("BadStatus")
	}
	c.rejected = append(c.rejected, id)
	c.status[id] = eth.StatusRefunded
	return nil
}

func (c *fakeChain) Confirm(id uint64, h [32]byte) error {
	if c.status[id] != eth.StatusAccepted {
		return errors.New("BadStatus")
	}
	c.confirmed[id] = h
	c.status[id] = eth.StatusConfirmed
	return nil
}

type fakeQwid struct {
	height         int64
	balance        int64
	loc            map[[32]byte]qwid.Location
	broadcasts     [][]byte
	broadcastErr   error
	broadcastPanic bool
	pending        []qwid.PendingTx
	tokens         map[common.Address]bool
	tokensErr      error
	refreshes      int
	refreshErr     error
	cannotSign     bool
	canSignErr     error
	canSignCalls   int
	sentCount      int64
	sentRecent     [][32]byte
	sentErr        error
	heightErr      error
	// rewindSeqs is the rewind sequence each Tip call returns, in order.
	// Empty: every Tip reports 0.
	rewindSeqs []uint64

	// voidAt: the block that voided a delivery, as RPC VOID answers it.
	// Unset for a delivery that reads voided is an error, never a default:
	// a default of the current height would hide R2-SALE-02 review F3.
	voidAt map[[32]byte]int64
	// voidErr fails every VOID read (a fault, an older node); voidLeft is a
	// void record VOID still holds while DETS reads otherwise; onVoid runs
	// at each VOID read (blocks applied meanwhile).
	voidErr  error
	voidLeft map[[32]byte]int64
	onVoid   func()

	// credit: a delivery's settled credit as CRED answers it; none by
	// default. creditErr fails every CRED read.
	credit    map[[32]byte]qwid.Credit
	creditErr error
}

func (q *fakeQwid) Credit(h [32]byte) (qwid.Credit, bool, error) {
	if q.creditErr != nil {
		return qwid.Credit{}, false, q.creditErr
	}
	c, ok := q.credit[h]
	return c, ok, nil
}

func (q *fakeQwid) VoidHeight(h [32]byte) (int64, bool, error) {
	if q.onVoid != nil {
		q.onVoid()
	}
	if q.voidErr != nil {
		return 0, false, q.voidErr
	}
	if q.loc[h] != qwid.LocVoided {
		if c, ok := q.voidLeft[h]; ok {
			return c, true, nil
		}
		return 0, false, nil
	}
	c, ok := q.voidAt[h]
	if !ok {
		return 0, false, errors.New("fake: no void block set")
	}
	return c, true, nil
}

// void makes the delivery read voided by the block at c.
func (h *harness) void(hash [32]byte, c int64) {
	if h.q.voidAt == nil {
		h.q.voidAt = map[[32]byte]int64{}
	}
	h.q.loc[hash], h.q.voidAt[hash] = qwid.LocVoided, c
}

func (q *fakeQwid) SentHistory(common.Address) (int64, [][32]byte, error) {
	if q.sentErr != nil {
		return 0, nil, q.sentErr
	}
	return q.sentCount, q.sentRecent, nil
}

// send records hash as the hot account's next on-chain sent transaction.
func (q *fakeQwid) send(hash [32]byte) {
	q.sentCount++
	q.sentRecent = append(q.sentRecent, hash)
	if len(q.sentRecent) > 50 {
		q.sentRecent = q.sentRecent[len(q.sentRecent)-50:]
	}
}

func newQwid() *fakeQwid {
	return &fakeQwid{height: 50, balance: 1_000_000 * 1e8, loc: map[[32]byte]qwid.Location{}}
}

func (q *fakeQwid) RefreshEncryption() error {
	if q.refreshErr != nil {
		return q.refreshErr
	}
	q.refreshes++
	return nil
}
func (q *fakeQwid) CanSign() (bool, error) {
	q.canSignCalls++
	if q.canSignErr != nil {
		return false, q.canSignErr
	}
	return !q.cannotSign, nil
}
func (q *fakeQwid) Height() (int64, error) {
	if q.heightErr != nil {
		return 0, q.heightErr
	}
	return q.height, nil
}

func (q *fakeQwid) Tip() (int64, uint64, error) {
	h, err := q.Height()
	if err != nil {
		return 0, 0, err
	}
	if len(q.rewindSeqs) == 0 {
		return h, 0, nil
	}
	seq := q.rewindSeqs[0]
	q.rewindSeqs = q.rewindSeqs[1:]
	return h, seq, nil
}
func (q *fakeQwid) Balance(common.Address) (int64, error) { return q.balance, nil }
func (q *fakeQwid) Location(h [32]byte) (qwid.Location, error) {
	return q.loc[h], nil
}
func (q *fakeQwid) Broadcast(b []byte) error {
	if q.broadcastPanic {
		panic("crash before the node got it")
	}
	q.broadcasts = append(q.broadcasts, append([]byte(nil), b...))
	return q.broadcastErr
}
func (q *fakeQwid) PendingFrom(common.Address) ([]qwid.PendingTx, error) { return q.pending, nil }
func (q *fakeQwid) IsToken(a common.Address) (bool, error) {
	if q.tokensErr != nil {
		return false, q.tokensErr
	}
	for k, v := range q.tokens {
		if v && k.ByteValue == a.ByteValue {
			return true, nil
		}
	}
	return false, nil
}

type builder struct {
	calls int
	q     *fakeQwid
	// refreshesAtBuild records how many encryption refreshes preceded each build.
	refreshesAtBuild []int
	err              error
}

func (b *builder) build(id uint64, to common.Address, amount int64) ([32]byte, []byte, error) {
	if b.err != nil {
		return [32]byte{}, nil, b.err
	}
	b.calls++
	b.refreshesAtBuild = append(b.refreshesAtBuild, b.q.refreshes)
	var h [32]byte
	h[0], h[1] = 0xd0, byte(b.calls)
	// Fake bytes: 't','x', the build number, the amount's low byte, then the
	// stamped height (the QWID height at build), read back by fakeStamp.
	return h, append([]byte{'t', 'x', byte(b.calls), byte(amount)}, common.GetByteInt64(b.q.height)...), nil
}

// fakeStamp reads the stamped height out of the builder's fake bytes.
func fakeStamp(b []byte) (int64, error) {
	if len(b) != 12 || b[0] != 't' || b[1] != 'x' {
		return 0, errors.New("not a fake delivery")
	}
	return common.GetInt64FromByte(b[4:]), nil
}

type alerts struct{ msgs []string }

func (a *alerts) Alert(m string) { a.msgs = append(a.msgs, m) }
func (a *alerts) count(sub string) int {
	n := 0
	for _, m := range a.msgs {
		if strings.Contains(m, sub) {
			n++
		}
	}
	return n
}

// ---- harness ----

type harness struct {
	t     *testing.T
	path  string
	st    *store.Store
	chain *fakeChain
	q     *fakeQwid
	b     *builder
	al    *alerts
	e     *Engine
	cfg   Config
}

func addrOf(t *testing.T, b []byte) common.Address {
	t.Helper()
	var a common.Address
	if err := a.Init(b); err != nil {
		t.Fatal(err)
	}
	return a
}

var buyerQwid = [20]byte{0x51, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{t: t, path: filepath.Join(t.TempDir(), "sale.json"), chain: newChain(), q: newQwid(), al: &alerts{}}
	h.b = &builder{q: h.q}
	// The bot's clock follows the fake Ethereum clock, so tests move both.
	h.cfg = Config{HotAddress: addrOf(t, bytes.Repeat([]byte{0x77}, 20)), Clock: func() time.Time { return time.Unix(h.chain.now, 0) }}
	h.reopen()
	return h
}

// reopen starts a new Engine over the same store file, as after a restart.
func (h *harness) reopen() {
	h.t.Helper()
	st, err := store.Open(h.path)
	if err != nil {
		h.t.Fatal(err)
	}
	h.st = st
	h.e = New(h.cfg, st, h.chain, h.q, h.b.build, h.al)
	h.e.stamp = fakeStamp
}

func (h *harness) step() {
	h.t.Helper()
	if err := h.e.Step(); err != nil {
		h.t.Fatalf("Step: %v", err)
	}
}

func (h *harness) rec(id uint64) store.Record {
	h.t.Helper()
	r, ok := h.st.Get(id)
	if !ok {
		h.t.Fatalf("no record %d", id)
	}
	return r
}

func (h *harness) purchase(id uint64, qwd uint64) {
	h.chain.add(eth.Purchase{ID: id, Qwid: buyerQwid, QwdAmount: qwd, CreatedAt: h.chain.now - int64(WithdrawalPeriod/time.Second) - 60})
}

// ---- tests ----

func TestHappyPath(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 500*1e8)

	h.step()
	if r := h.rec(1); r.State != store.StateAccepted || r.QwdAmount != 500*1e8 || r.Qwid != buyerQwid {
		t.Fatalf("after step 1: %+v", r)
	}
	if len(h.chain.accepted) != 1 {
		t.Fatal("not accepted on Ethereum")
	}
	h.step()
	r := h.rec(1)
	if r.State != store.StateSigned || h.b.calls != 1 || len(h.q.broadcasts) != 1 || !bytes.Equal(h.q.broadcasts[0], r.QwidTxBytes) {
		t.Fatalf("after step 2: %+v builds=%d broadcasts=%d", r, h.b.calls, len(h.q.broadcasts))
	}
	h.q.loc[r.QwidTxHash] = qwid.LocPending
	h.step()
	h.q.loc[r.QwidTxHash] = qwid.LocInEscrow
	h.step()
	if len(h.q.broadcasts) != 2 {
		t.Fatalf("broadcasts = %d, want 2 (one re-broadcast while pending, none in escrow)", len(h.q.broadcasts))
	}
	h.q.loc[r.QwidTxHash] = qwid.LocSettled
	settle := int64(50 + qwid.EscrowDelayBlocks) // stamped at 50, never settled earlier (M6)
	h.q.height = settle
	h.step()
	if r := h.rec(1); r.State != store.StateSettled || r.SettledHeight != settle {
		t.Fatalf("after settle: %+v", r)
	}
	h.q.height = settle + 5
	h.step()
	if len(h.chain.confirmed) != 0 {
		t.Fatal("confirmed before 6 blocks")
	}
	h.q.height = settle + 6
	h.e.cfg.CheckConfirmation = func(store.Record) error { return errors.New("confirmation witness unavailable") }
	if h.e.Step() == nil || len(h.chain.confirmed) != 0 || h.rec(1).State != store.StateSettled {
		t.Fatal("confirmation must wait for independent witness")
	}
	h.e.cfg.CheckConfirmation = nil
	h.step()
	if got := h.chain.confirmed[1]; got != r.QwidTxHash {
		t.Fatalf("confirmed with %x, want %x", got, r.QwidTxHash)
	}
	if r := h.rec(1); r.State != store.StateConfirmed {
		t.Fatalf("final: %+v", r)
	}
	if h.b.calls != 1 || h.st.LastEthBlock() != 11 {
		t.Fatalf("builds=%d lastEthBlock=%d", h.b.calls, h.st.LastEthBlock())
	}
	// Idempotent: nothing more happens.
	h.step()
	if len(h.chain.confirmed) != 1 || len(h.chain.accepted) != 1 || h.b.calls != 1 {
		t.Fatal("a later step repeated an action")
	}
}

func crashOnce(t *testing.T, h *harness) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Fatal("expected the simulated crash")
		}
	}()
	_ = h.e.Step()
}

func TestCrashAfterPutBeforeBroadcast(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 500*1e8)
	h.step() // accepted
	h.q.broadcastPanic = true
	crashOnce(t, h)
	r := h.rec(1)
	if r.State != store.StateSigned || h.b.calls != 1 || len(h.q.broadcasts) != 0 {
		t.Fatalf("after crash: %+v builds=%d", r, h.b.calls)
	}

	h.q.broadcastPanic = false
	h.reopen()
	h.step()
	if h.b.calls != 1 {
		t.Fatalf("BuildDelivery called again (%d)", h.b.calls)
	}
	if len(h.q.broadcasts) != 1 || !bytes.Equal(h.q.broadcasts[0], r.QwidTxBytes) {
		t.Fatalf("re-broadcast %x, want the stored bytes %x", h.q.broadcasts, r.QwidTxBytes)
	}
}

func TestNeverResignsWhenUnknown(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 500*1e8)
	h.step()
	h.step()
	signed := h.rec(1)
	// The node never hears of it, and broadcasting fails half the time.
	for i := 0; i < 20; i++ {
		if i%2 == 0 {
			h.q.broadcastErr = errors.New("node refused")
		} else {
			h.q.broadcastErr = nil
		}
		_ = h.e.Step()
		if i == 10 {
			h.reopen()
		}
	}
	if h.b.calls != 1 {
		t.Fatalf("%d signatures, want 1", h.b.calls)
	}
	if len(h.q.broadcasts) != 21 {
		t.Fatalf("%d broadcasts, want 21", len(h.q.broadcasts))
	}
	for _, b := range h.q.broadcasts {
		if !bytes.Equal(b, signed.QwidTxBytes) {
			t.Fatal("broadcast bytes changed")
		}
	}
	if r := h.rec(1); r.State != store.StateSigned || r.QwidTxHash != signed.QwidTxHash {
		t.Fatalf("record changed: %+v", r)
	}
}

func TestRejectsDelegatedRecipient(t *testing.T) {
	h := newHarness(t)
	var deleg [20]byte
	d := common.GetDelegatedAccountAddress(5)
	copy(deleg[:], d.GetBytes())
	h.chain.add(eth.Purchase{ID: 1, Qwid: deleg, QwdAmount: 1e8, CreatedAt: h.chain.now})
	// A registered DEX token, read fresh from the node.
	var tok [20]byte
	copy(tok[:], bytes.Repeat([]byte{0x99}, 20))
	h.q.tokens = map[common.Address]bool{addrOf(t, tok[:]): true}
	h.chain.add(eth.Purchase{ID: 2, Qwid: tok, QwdAmount: 1e8, CreatedAt: h.chain.now})
	h.step()
	for _, id := range []uint64{1, 2} {
		r := h.rec(id)
		if r.State != store.StateRejected || r.Note == "" {
			t.Fatalf("purchase %d: %+v", id, r)
		}
	}
	if !strings.Contains(h.rec(1).Note, "delegated") || !strings.Contains(h.rec(2).Note, "token") {
		t.Fatalf("notes: %q %q", h.rec(1).Note, h.rec(2).Note)
	}
	if len(h.chain.rejected) != 2 || len(h.chain.accepted) != 0 || h.b.calls != 0 {
		t.Fatal("rejected purchases were accepted or delivered")
	}
}

func TestRecipientCheckedAgainBeforeBuilding(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.step() // accepted
	// The buyer's address became a registered token after acceptance.
	h.q.tokens = map[common.Address]bool{addrOf(t, buyerQwid[:]): true}
	h.step()
	h.step()
	if h.b.calls != 0 || h.rec(1).State != store.StateAccepted {
		t.Fatal("built a delivery to a refused recipient")
	}
	if h.al.count("purchase 1") != 1 {
		t.Fatalf("alerts: %q", h.al.msgs)
	}
}

// TestTokenLookupErrorRefusesDelivery: a token lookup the node does not
// answer neither accepts, rejects nor delivers (R4-STATE-02: one LTKN ‖
// recipient per purchase).
func TestTokenLookupErrorRefusesDelivery(t *testing.T) {
	h := newHarness(t)
	h.q.tokensErr = errors.New("LTKN: Timeout")
	h.purchase(1, 1e8)
	if err := h.e.Step(); err == nil || !strings.Contains(err.Error(), "token lookup") {
		t.Fatalf("Step without a token answer: %v", err)
	}
	if r := h.rec(1); r.State != store.StateSeen || len(h.chain.accepted) != 0 || len(h.chain.rejected) != 0 {
		t.Fatalf("purchase decided without a token answer: %+v", r)
	}
	h.q.tokensErr = nil
	h.step() // accepted
	h.q.tokensErr = errors.New("LTKN: Timeout")
	for i := 0; i < 2; i++ {
		if err := h.e.Step(); err == nil {
			t.Fatal("Step without a token answer reported nothing")
		}
	}
	if h.b.calls != 0 || h.rec(1).State != store.StateAccepted {
		t.Fatal("built a delivery without a token answer")
	}
	h.q.tokensErr = nil
	h.step()
	if h.b.calls != 1 {
		t.Fatalf("delivery not built once the node answers: %d builds", h.b.calls)
	}
}

func TestDoesNotAcceptNearTimeout(t *testing.T) {
	h := newHarness(t)
	day := int64(RefundTimeout / time.Second)
	margin := int64(4*3600) + int64(acceptFinality/time.Second)
	// Exactly at the margin plus Ethereum finality: too late.
	h.chain.add(eth.Purchase{ID: 1, Qwid: buyerQwid, QwdAmount: 1e8, CreatedAt: h.chain.now - (day - margin)})
	// One second earlier: still fine.
	h.chain.add(eth.Purchase{ID: 2, Qwid: buyerQwid, QwdAmount: 1e8, CreatedAt: h.chain.now - (day - margin) + 1})
	h.step()
	h.step()
	if r := h.rec(1); r.State != store.StateSeen {
		t.Fatalf("purchase 1 accepted near timeout: %+v", r)
	}
	if r := h.rec(2); r.State == store.StateSeen {
		t.Fatalf("purchase 2 not accepted: %+v", r)
	}
	if len(h.chain.rejected) != 0 {
		t.Fatal("a late purchase must be left for the buyer to refund, not rejected")
	}
	if n := h.al.count("purchase 1"); n != 1 {
		t.Fatalf("%d alerts for purchase 1, want exactly one: %q", n, h.al.msgs)
	}
}

func TestDoesNotAcceptWithoutBalance(t *testing.T) {
	h := newHarness(t)
	h.cfg.DeliveryFee = 10
	h.reopen()
	h.q.balance = 1000 + 3*10
	h.purchase(1, 500) // accepted, then signed: outstanding
	h.step()
	h.purchase(2, 300) // accepted: outstanding
	h.step()
	if h.rec(1).State != store.StateSigned || h.rec(2).State != store.StateAccepted {
		t.Fatalf("setup: %v %v", h.rec(1).State, h.rec(2).State)
	}
	h.purchase(3, 201) // 500+300+201 > 1000
	h.step()
	h.step()
	if r := h.rec(3); r.State != store.StateSeen {
		t.Fatalf("accepted without balance: %+v", r)
	}
	if h.al.count("purchase 3") != 1 {
		t.Fatalf("alerts: %q", h.al.msgs)
	}
	// Two at once that fit only one by one.
	h.q.balance = 500 + 300 + 201 + 3*10
	h.purchase(4, 201)
	h.step()
	if h.rec(3).State == store.StateSeen || h.rec(4).State != store.StateSeen {
		t.Fatalf("one step accepted beyond the balance: 3=%v 4=%v", h.rec(3).State, h.rec(4).State)
	}
	// A settled delivery is no longer outstanding.
	h.q.loc[h.rec(1).QwidTxHash] = qwid.LocSettled
	h.q.height += qwid.EscrowDelayBlocks
	h.step()
	h.step()
	if h.rec(1).State != store.StateSettled || h.rec(4).State == store.StateSeen {
		t.Fatalf("settled delivery still counted: 1=%v 4=%v", h.rec(1).State, h.rec(4).State)
	}
}

func TestCancelledDeliveryHalts(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.step()
	h.step()
	r := h.rec(1)
	h.void(r.QwidTxHash, 1000)
	h.q.height = 1000
	h.step()
	n := len(h.q.broadcasts)
	// A rewind can still undo the void: no halt until it is final (R2-SALE-02).
	h.q.height = 1000 + common.MaxForkRewindDepth
	h.step()
	if got := h.rec(1); got.State != store.StateSigned || got.VoidedHeight != 1000 {
		t.Fatalf("before the void is final: state %v, voided at %d", got.State, got.VoidedHeight)
	}
	h.q.height++
	h.step()
	h.step()
	if got := h.rec(1); got.State != store.StateHalted {
		t.Fatalf("state %v", got.State)
	}
	if len(h.chain.confirmed) != 0 || h.b.calls != 1 || len(h.q.broadcasts) != n {
		t.Fatal("a cancelled delivery was confirmed, re-signed or re-broadcast")
	}
	if h.al.count("purchase 1") != 2 || h.al.count("halted") != 1 {
		t.Fatalf("alerts: %q", h.al.msgs)
	}
}

// R2-SALE-02: a void that a rewind undoes is not final. The delivery is
// back, settles, and the purchase is confirmed; nothing is halted. The
// settlement is confirmed only as deep as the void would have had to be: a
// rewind back to the cancellation's branch voids it again (review F5).
func TestVoidedThenSettledConfirms(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.step()
	h.step()
	r := h.rec(1)
	h.void(r.QwidTxHash, 50+qwid.EscrowDelayBlocks)
	h.q.height = 50 + qwid.EscrowDelayBlocks
	h.step()
	h.q.height += 50
	h.step()
	h.q.loc[r.QwidTxHash] = qwid.LocSettled // the cancellation's block was rewound
	h.step()
	settled := h.q.height
	if got := h.rec(1); got.State != store.StateSettled || got.VoidedHeight != 50+qwid.EscrowDelayBlocks {
		t.Fatalf("after the rewind: state %v, voided at %d", got.State, got.VoidedHeight)
	}
	h.q.height = settled + common.MaxForkRewindDepth
	h.step()
	if got := h.rec(1); got.State != store.StateSettled || len(h.chain.confirmed) != 0 {
		t.Fatalf("confirmed %d blocks after a settlement that followed a void", h.q.height-settled)
	}
	h.q.height++
	h.step()
	if got := h.rec(1); got.State != store.StateConfirmed || len(h.chain.confirmed) != 1 {
		t.Fatalf("state %v, confirms %d", got.State, len(h.chain.confirmed))
	}
	if h.al.count("halted") != 0 {
		t.Fatalf("alerts: %q", h.al.msgs)
	}
}

func TestWatchdogAlertsOnForeignTransfer(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.step()
	h.step()
	ours := h.rec(1).QwidTxHash
	foreign := [32]byte{0xfe, 0xed}
	h.q.pending = []qwid.PendingTx{
		{Hash: ours, Sender: h.cfg.HotAddress, Amount: 1e8, Pool: "escrow"},
		{Hash: foreign, Sender: h.cfg.HotAddress, Amount: 1e8, Pool: "escrow"},
	}
	h.step()
	h.step()
	if n := h.al.count(hex.EncodeToString(foreign[:])); n != 1 {
		t.Fatalf("%d alerts naming the foreign transfer, want 1: %q", n, h.al.msgs)
	}
	if h.al.count(hex.EncodeToString(ours[:])) != 0 {
		t.Fatalf("alerted on our own delivery: %q", h.al.msgs)
	}
	if len(h.chain.confirmed) != 0 || h.b.calls != 1 {
		t.Fatal("the watchdog acted")
	}
	// A foreign pending transfer stops new accepts and deliveries.
	h.purchase(2, 1e8)
	h.step()
	h.step()
	if st := h.rec(2).State; st != store.StateSeen {
		t.Fatalf("purchase 2 %q while a foreign hot transfer is pending, want seen", st)
	}
}

func TestConfirmWaitsForSettledNotEscrow(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.step()
	h.step()
	r := h.rec(1)
	h.q.loc[r.QwidTxHash] = qwid.LocInEscrow
	for i := 0; i < 50; i++ {
		h.q.height += 1000
		h.step()
	}
	if len(h.chain.confirmed) != 0 || h.rec(1).State != store.StateSigned {
		t.Fatal("confirmed a delivery still in escrow")
	}
	// Settled, then reverted to escrow before the confirmations: wait.
	h.q.loc[r.QwidTxHash] = qwid.LocSettled
	h.step()
	h.q.loc[r.QwidTxHash] = qwid.LocInEscrow
	h.q.height += 100
	h.step()
	if len(h.chain.confirmed) != 0 {
		t.Fatal("confirmed a delivery that is no longer settled")
	}
}

func TestRefreshesEncryptionBeforeBuilding(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.step()
	h.q.refreshErr = errors.New("node down")
	if err := h.e.Step(); err == nil {
		t.Fatal("Step ignored a failed encryption refresh")
	}
	if h.b.calls != 0 || h.rec(1).State != store.StateAccepted {
		t.Fatal("built a delivery without the node's current schemes")
	}
	h.q.refreshErr = nil
	before := h.q.refreshes
	h.step()
	if h.b.calls != 1 || h.b.refreshesAtBuild[0] != before+1 {
		t.Fatalf("build not preceded by this step's refresh: %v (before %d)", h.b.refreshesAtBuild, before)
	}
}

func TestStoreWriteErrorIsFatal(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.step() // accepted
	if err := h.st.Close(); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(h.path)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	err := h.e.Step()
	if err == nil || !IsFatal(err) {
		t.Fatalf("Step = %v, want a fatal store error", err)
	}
	if len(h.q.broadcasts) != 0 {
		t.Fatal("broadcast a delivery that was not stored")
	}
	if h.rec(1).State != store.StateAccepted {
		t.Fatal("state changed without a write")
	}

	// Ingest: SetLastEthBlock failing is fatal too.
	os.Chmod(dir, 0o700)
	h2 := newHarness(t)
	h2.purchase(1, 1e8)
	os.Chmod(filepath.Dir(h2.path), 0o500)
	defer os.Chmod(filepath.Dir(h2.path), 0o700)
	if err := h2.e.Step(); err == nil || !IsFatal(err) {
		t.Fatalf("ingest: Step = %v, want a fatal store error", err)
	}
	if len(h2.chain.accepted) != 0 {
		t.Fatal("accepted a purchase that was never stored")
	}
}

func TestRefundedWhileDown(t *testing.T) {
	// Seen, refunded by its buyer while the bot was down: not accepted.
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.chain.acceptErr = errors.New("rpc down")
	_ = h.e.Step()
	h.chain.acceptErr = nil
	h.chain.status[1] = eth.StatusRefunded
	h.purchase(2, 1e8)
	h.purchase(3, 1e8)
	h.reopen()
	h.step()
	if r := h.rec(1); r.State != store.StateRejected || !strings.Contains(r.Note, "refunded") {
		t.Fatalf("purchase 1: %+v", r)
	}
	if len(h.chain.accepted) != 2 { // 2 and 3
		t.Fatalf("accepted %v", h.chain.accepted)
	}

	// Accepted, owner-refunded before the delivery was signed: no delivery.
	h.chain.status[2] = eth.StatusRefunded
	h.step() // 3 gets signed
	if r := h.rec(2); r.State != store.StateRejected {
		t.Fatalf("purchase 2: %+v", r)
	}
	if h.b.calls != 1 {
		t.Fatalf("builds = %d, want only purchase 3", h.b.calls)
	}

	// Signed, owner-refunded (the runbook): never broadcast again, never
	// re-signed, Halted once the delivery is voided.
	h.chain.status[3] = eth.StatusRefunded
	n := len(h.q.broadcasts)
	h.step()
	h.step()
	if len(h.q.broadcasts) != n || h.rec(3).State != store.StateSigned {
		t.Fatalf("broadcast a delivery for a refunded purchase (%d -> %d)", n, len(h.q.broadcasts))
	}
	if h.al.count("purchase 3") != 1 {
		t.Fatalf("alerts: %q", h.al.msgs)
	}
	h.void(h.rec(3).QwidTxHash, h.q.height)
	h.step()
	if h.rec(3).State != store.StateSigned {
		t.Fatalf("purchase 3 halted before its void was final: %+v", h.rec(3))
	}
	h.q.height += common.MaxForkRewindDepth + 1 // R2-SALE-02
	h.step()
	if h.rec(3).State != store.StateHalted || h.b.calls != 1 || len(h.chain.confirmed) != 0 {
		t.Fatalf("purchase 3: %+v builds=%d", h.rec(3), h.b.calls)
	}
}

func TestSeenAcceptedOnChainWithoutIntentIsParked(t *testing.T) {
	// The contract says Accepted, but this store never recorded an intent to
	// accept: a lost or restored store. A delivery may already exist on QWID,
	// so the bot must not deliver (final review I1).
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.chain.status[1] = eth.StatusAccepted
	h.step()
	r := h.rec(1)
	if r.State != store.StateForeign || !strings.Contains(r.Note, "without our intent") {
		t.Fatalf("%+v", r)
	}
	if h.al.count("without our intent") != 1 || h.al.count("release") != 1 {
		t.Fatalf("alerts: %q", h.al.msgs)
	}
	for i := 0; i < 3; i++ {
		h.step()
	}
	if h.b.calls != 0 || len(h.q.broadcasts) != 0 || len(h.chain.accepted) != 0 {
		t.Fatalf("acted on a foreign accept: builds=%d broadcasts=%d accepted=%v", h.b.calls, len(h.q.broadcasts), h.chain.accepted)
	}
	if h.rec(1).State != store.StateForeign {
		t.Fatal("left Foreign on its own")
	}

	// The operator verified QWID and released it: delivered once.
	if err := h.st.Release(1); err != nil {
		t.Fatal(err)
	}
	h.step()
	if h.b.calls != 1 || h.rec(1).State != store.StateSigned {
		t.Fatalf("not delivered after release: builds=%d %+v", h.b.calls, h.rec(1))
	}
}

func TestForeignRefundedBecomesRejected(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.chain.status[1] = eth.StatusAccepted
	h.step()
	h.chain.status[1] = eth.StatusRefunded // the owner refunded it
	h.step()
	if r := h.rec(1); r.State != store.StateRejected || h.b.calls != 0 {
		t.Fatalf("%+v builds=%d", r, h.b.calls)
	}
}

func TestAcceptSentThenCrashAdoptsAccepted(t *testing.T) {
	// The intent is stored, accept() is mined, the bot crashes before
	// storing Accepted: on restart the purchase is ours and is delivered once.
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.chain.acceptPanic = true
	crashOnce(t, h)
	if r := h.rec(1); r.State != store.StateAcceptSent {
		t.Fatalf("intent not stored before accept(): %+v", r)
	}
	h.chain.acceptPanic = false
	h.reopen()
	h.step()
	if r := h.rec(1); r.State != store.StateAccepted {
		t.Fatalf("after restart: %+v", r)
	}
	h.step()
	if h.b.calls != 1 || h.rec(1).State != store.StateSigned || len(h.chain.accepted) != 1 {
		t.Fatalf("builds=%d state=%v accepted=%v", h.b.calls, h.rec(1).State, h.chain.accepted)
	}
	if h.al.count("intent") != 0 {
		t.Fatalf("our own accept was reported as foreign: %q", h.al.msgs)
	}
}

func TestAcceptSentPendingResentBeforeDeadline(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.chain.acceptErr = errors.New("rpc down")
	if err := h.e.Step(); err == nil {
		t.Fatal("accept failure not reported")
	}
	if r := h.rec(1); r.State != store.StateAcceptSent || len(h.chain.accepted) != 0 {
		t.Fatalf("%+v accepted=%v", r, h.chain.accepted)
	}
	h.chain.acceptErr = nil
	h.step()
	if r := h.rec(1); r.State != store.StateAccepted || len(h.chain.accepted) != 1 {
		t.Fatalf("not resent: %+v accepted=%v", r, h.chain.accepted)
	}
}

func TestAcceptSentPendingNotResentPastDeadline(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.chain.acceptErr = errors.New("rpc down")
	_ = h.e.Step()
	h.chain.acceptErr = nil
	h.chain.now += int64((RefundTimeout - 4*time.Hour) / time.Second) // past createdAt + 24h - margin
	h.step()
	h.step()
	if r := h.rec(1); r.State != store.StateAcceptSent || len(h.chain.accepted) != 0 {
		t.Fatalf("accept resent past the deadline: %+v accepted=%v", r, h.chain.accepted)
	}
	if h.al.count("purchase 1") != 1 {
		t.Fatalf("alerts: %q", h.al.msgs)
	}
	// The buyer refunds after the timeout.
	h.chain.status[1] = eth.StatusRefunded
	h.step()
	if r := h.rec(1); r.State != store.StateRejected || h.b.calls != 0 {
		t.Fatalf("%+v builds=%d", r, h.b.calls)
	}
}

func TestCannotSignNeitherAcceptsNorBuilds(t *testing.T) {
	// After a primary pause the hot account may have no registered key of the
	// live scheme: every delivery would be refused (final review I2).
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.chain.finStatus = map[uint64]uint8{1: eth.StatusPending}
	h.step() // purchase 1 accepted while the bot can sign; build waits for finality
	if h.rec(1).State != store.StateAccepted {
		t.Fatalf("%+v", h.rec(1))
	}
	h.q.cannotSign = true
	delete(h.chain.finStatus, 1)
	h.purchase(2, 1e8)
	for i := 0; i < 3; i++ {
		h.step()
	}
	if h.b.calls != 0 || h.rec(1).State != store.StateAccepted {
		t.Fatalf("built without a signing key: builds=%d %+v", h.b.calls, h.rec(1))
	}
	if r := h.rec(2); r.State != store.StateSeen || len(h.chain.accepted) != 1 {
		t.Fatalf("accepted an undeliverable purchase: %+v accepted=%v", r, h.chain.accepted)
	}
	if n := h.al.count("cannot sign"); n != 1 {
		t.Fatalf("%d signing alerts, want 1: %q", n, h.al.msgs)
	}

	// The spare is registered: the bot resumes.
	h.q.cannotSign = false
	h.step()
	if h.b.calls != 1 || h.rec(2).State != store.StateAccepted {
		t.Fatalf("did not resume: builds=%d %+v", h.b.calls, h.rec(2))
	}
}

func TestCanSignErrorIsTreatedAsCannotSign(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.q.canSignErr = errors.New("PUBA timeout")
	if err := h.e.Step(); err == nil {
		t.Fatal("CanSign error not reported")
	}
	if r := h.rec(1); r.State != store.StateSeen || len(h.chain.accepted) != 0 {
		t.Fatalf("accepted without knowing it can sign: %+v", r)
	}
}

func TestSettledAlreadyConfirmedOnChain(t *testing.T) {
	// Crash after confirm() was mined, before the store said so.
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.step()
	h.step()
	r := h.rec(1)
	h.q.loc[r.QwidTxHash] = qwid.LocSettled
	h.q.height += qwid.EscrowDelayBlocks
	h.step()
	h.chain.status[1] = eth.StatusConfirmed
	h.step()
	if h.rec(1).State != store.StateConfirmed || len(h.chain.confirmed) != 0 {
		t.Fatal("did not record the on-chain confirmation")
	}
}

func TestQwdAmountBeyondInt64NotAccepted(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, math.MaxInt64+1)
	h.purchase(2, 1e8)
	h.step()
	h.step()
	if len(h.chain.accepted) != 1 || h.chain.accepted[0] != 2 || len(h.chain.rejected) != 0 {
		t.Fatalf("accepted %v rejected %v", h.chain.accepted, h.chain.rejected)
	}
	if r, ok := h.st.Get(1); ok && r.State != store.StateSeen {
		t.Fatalf("purchase 1: %+v", r)
	}
	if h.al.count("purchase 1") != 1 {
		t.Fatalf("alerts: %q", h.al.msgs)
	}
	if h.b.calls != 1 {
		t.Fatal("built a delivery for the oversized purchase")
	}
}

func TestDefaults(t *testing.T) {
	c := Config{}.withDefaults()
	if c.AcceptMargin != 4*time.Hour || c.SettleConfirmations != 6 || c.DeliveryFee <= 0 || c.BlockRange == 0 {
		t.Fatalf("defaults: %+v", c)
	}
}

func TestBuildWaitsForFinalizedAccept(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.chain.finStatus = map[uint64]uint8{1: eth.StatusPending}
	h.step() // accepted: latest says Accepted, finalized still Pending
	for i := 0; i < 5; i++ {
		h.step()
	}
	if h.b.calls != 0 || h.rec(1).State != store.StateAccepted {
		t.Fatalf("built before accept() was finalized: builds=%d state=%v", h.b.calls, h.rec(1).State)
	}
	if len(h.chain.accepted) != 1 {
		t.Fatalf("accept re-sent: %v", h.chain.accepted)
	}
	if len(h.al.msgs) != 0 {
		t.Fatalf("waiting for finality is normal, no alert: %q", h.al.msgs)
	}
	delete(h.chain.finStatus, 1) // finalized caught up
	h.step()
	if h.b.calls != 1 || h.rec(1).State != store.StateSigned {
		t.Fatalf("not built after finality: builds=%d state=%v", h.b.calls, h.rec(1).State)
	}
}

func TestExpiredUnincludedDeliveryHalts(t *testing.T) {
	for _, loc := range []qwid.Location{qwid.LocUnknown, qwid.LocPending} {
		h := newHarness(t)
		h.purchase(1, 500*1e8)
		h.step()
		stamp := h.q.height
		h.step()
		signed := h.rec(1)
		if signed.State != store.StateSigned {
			t.Fatalf("not signed: %+v", signed)
		}
		h.q.loc[signed.QwidTxHash] = loc

		// At the threshold (stamp + 8640 + 128) a rewind could in principle
		// still bring back a block that included it: keep re-broadcasting.
		h.q.height = stamp + common.MaxTransactionAgeBlocks + common.MaxForkRewindDepth
		before := len(h.q.broadcasts)
		h.step()
		if r := h.rec(1); r.State != store.StateSigned {
			t.Fatalf("%v: halted at the threshold: %+v", loc, r)
		}
		if len(h.q.broadcasts) != before+1 {
			t.Fatalf("%v: no re-broadcast below expiry", loc)
		}
		if h.al.count("expired") != 0 {
			t.Fatalf("%v: expiry alert too early: %q", loc, h.al.msgs)
		}

		// One block past it: it can never be included.
		h.q.height++
		before = len(h.q.broadcasts)
		h.step()
		r := h.rec(1)
		if r.State != store.StateHalted || r.Note != "delivery expired unincluded - safe to ownerRefund" {
			t.Fatalf("%v: after expiry: %+v", loc, r)
		}
		if r.QwidTxHash != signed.QwidTxHash || !bytes.Equal(r.QwidTxBytes, signed.QwidTxBytes) {
			t.Fatalf("%v: delivery replaced", loc)
		}
		h.step()
		if len(h.q.broadcasts) != before {
			t.Fatalf("%v: broadcast after expiry", loc)
		}
		if h.b.calls != 1 {
			t.Fatalf("%v: re-signed (%d builds)", loc, h.b.calls)
		}
		if n := h.al.count("expired unincluded"); n != 1 {
			t.Fatalf("%v: %d expiry alerts, want 1: %q", loc, n, h.al.msgs)
		}
		if len(h.chain.confirmed) != 0 || len(h.chain.rejected) != 0 {
			t.Fatalf("%v: touched the contract", loc)
		}
	}
}

func TestExpiryIgnoresEscrowedDelivery(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 500*1e8)
	h.step()
	h.step()
	r := h.rec(1)
	h.q.loc[r.QwidTxHash] = qwid.LocInEscrow
	h.q.height += 3 * common.MaxTransactionAgeBlocks
	h.step()
	if got := h.rec(1); got.State != store.StateSigned {
		t.Fatalf("an included delivery was halted: %+v", got)
	}
}

func TestSettledNotBeforeEscrowDelay(t *testing.T) {
	// The node says confirmed_db, but the QWID height is still below the
	// delivery's stamp + the escrow delay: it cannot have left escrow yet
	// (final review M6). No Settled, no confirm().
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.step()
	stamp := h.q.height
	h.step()
	r := h.rec(1)
	h.q.loc[r.QwidTxHash] = qwid.LocSettled
	h.q.height = stamp + qwid.EscrowDelayBlocks - 1
	n := len(h.q.broadcasts)
	for i := 0; i < 3; i++ {
		h.step()
	}
	if got := h.rec(1); got.State != store.StateSigned || len(h.chain.confirmed) != 0 {
		t.Fatalf("settled before stamp + escrow delay: %+v", got)
	}
	if len(h.q.broadcasts) != n {
		t.Fatal("re-broadcast a delivery treated as in escrow")
	}
	h.q.height = stamp + qwid.EscrowDelayBlocks
	h.step()
	if got := h.rec(1); got.State != store.StateSettled || got.SettledHeight != h.q.height {
		t.Fatalf("not settled at stamp + escrow delay: %+v", got)
	}
}

func TestRefundedSettledTooEarlyIsNotHalted(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.step()
	h.step()
	r := h.rec(1)
	h.chain.status[1] = eth.StatusRefunded
	h.q.loc[r.QwidTxHash] = qwid.LocSettled // too early to be true
	h.step()
	if got := h.rec(1); got.State != store.StateSigned {
		t.Fatalf("halted as delivered before the escrow delay: %+v", got)
	}
}

// A store restored from a backup taken before a delivery was signed must not
// sign that delivery again once the first one is on chain.
func TestRestoredStoreDoesNotDeliverTwice(t *testing.T) {
	h := newHarness(t)
	h.q.sentCount = 3 // the hot account's earlier history (opening, funding)
	h.purchase(1, 1e8)
	h.step() // guard initialised at 3; purchase 1 accepted
	if st := h.rec(1).State; st != store.StateAccepted {
		t.Fatalf("purchase 1 %q, want accepted", st)
	}
	if err := h.st.Close(); err != nil {
		t.Fatal(err)
	}
	backup, err := os.ReadFile(h.path)
	if err != nil {
		t.Fatal(err)
	}
	h.step() // delivery signed and broadcast
	first := h.rec(1).QwidTxHash
	if h.b.calls != 1 || first == ([32]byte{}) {
		t.Fatalf("no delivery built: calls %d", h.b.calls)
	}
	h.q.send(first) // included on QWID

	// The operator restores the backup.
	if err := h.st.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.path, backup, 0o600); err != nil {
		t.Fatal(err)
	}
	h.reopen()
	h.step()
	h.step()
	if h.b.calls != 1 {
		t.Fatalf("restored store built %d deliveries, want the first only", h.b.calls)
	}
	if st := h.rec(1).State; st != store.StateAccepted {
		t.Fatalf("purchase 1 %q, want it left accepted for the operator", st)
	}
	if h.al.count(hex.EncodeToString(first[:])) != 1 {
		t.Fatalf("no single alert naming the unknown delivery: %q", h.al.msgs)
	}
	// New purchases wait too.
	h.purchase(2, 1e8)
	h.step()
	if st := h.rec(2).State; st != store.StateSeen {
		t.Fatalf("purchase 2 %q while blocked, want seen", st)
	}

	// Runbook: park-restored, then acknowledge the unknown delivery.
	if _, err := h.st.ParkUnsigned("restored"); err != nil {
		t.Fatal(err)
	}
	if err := h.st.AckHotTx(first, "delivery of purchase 1 from the lost store"); err != nil {
		t.Fatal(err)
	}
	h.step()
	h.step()
	if st := h.rec(1).State; st != store.StateForeign {
		t.Fatalf("purchase 1 %q, want foreign", st)
	}
	if st := h.rec(2).State; st != store.StateSigned || h.b.calls != 2 {
		t.Fatalf("purchase 2 %q, %d builds; want it delivered once unblocked", st, h.b.calls)
	}
	if n, _ := h.st.HotSentChecked(); n != 4 {
		t.Fatalf("checked index %d, want 4", n)
	}
}

func TestHotGuardAcceptsOwnAndAckedHistory(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.step()
	h.step()
	h.q.send(h.rec(1).QwidTxHash) // our delivery
	sweep := [32]byte{0x5e}
	if err := h.st.AckHotTx(sweep, "Foundation sweep"); err != nil {
		t.Fatal(err)
	}
	h.q.send(sweep)
	h.purchase(2, 1e8)
	h.step()
	h.step()
	if st := h.rec(2).State; st != store.StateSigned {
		t.Fatalf("purchase 2 %q, want signed: own and acked history is clean", st)
	}
	if n, _ := h.st.HotSentChecked(); n != 2 {
		t.Fatalf("checked index %d, want 2", n)
	}
	if h.al.count("restored-store guard") != 0 {
		t.Fatalf("unexpected guard alert: %q", h.al.msgs)
	}
}

func TestHotGuardGapAndErrorsBlock(t *testing.T) {
	h := newHarness(t)
	h.step() // initialised at 0
	for i := 0; i < 60; i++ {
		h.q.send([32]byte{0xaa, byte(i)})
	}
	h.purchase(1, 1e8)
	h.step()
	if st := h.rec(1).State; st != store.StateSeen {
		t.Fatalf("purchase %q past an unverifiable gap, want seen", st)
	}
	if h.al.count("more than the node lists") != 1 {
		t.Fatalf("no gap alert: %q", h.al.msgs)
	}
	// After the operator verified them: the index moves past the gap.
	if err := h.st.SetHotSentChecked(60); err != nil {
		t.Fatal(err)
	}
	h.q.sentErr = errors.New("DETS timeout")
	if err := h.e.Step(); err == nil {
		t.Fatal("history error not reported")
	}
	if st := h.rec(1).State; st != store.StateSeen {
		t.Fatalf("purchase %q accepted with the history unreadable", st)
	}
	h.q.sentErr = nil
	h.step()
	if st := h.rec(1).State; st != store.StateAccepted {
		t.Fatalf("purchase %q, want accepted once clean", st)
	}
}

// A scheme replaced since the bot started: its wallet still holds the old
// signer, so nothing is accepted or built, and the alert says to restart.
func TestSchemeReplacedSinceStartBlocksAndAsksRestart(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.q.canSignErr = fmt.Errorf("can sign: %w", qwid.ErrSchemeReplaced)
	h.step() // not a pass error: the condition is alerted, not retried
	h.step()
	if r := h.rec(1); r.State != store.StateSeen || len(h.chain.accepted) != 0 {
		t.Fatalf("accepted with a superseded signer: %+v", r)
	}
	if n := h.al.count("signature scheme replaced since the bot started: restart the bot (and register the new key)"); n != 1 {
		t.Fatalf("%d replacement alerts, want 1: %q", n, h.al.msgs)
	}
}

// A small drop of the hot account's sent count (a reorg of a few blocks)
// re-initialises the guard there.
func TestHotGuardSmallDropReinitialises(t *testing.T) {
	h := newHarness(t)
	h.q.sentCount = 5
	h.step()
	if n, _ := h.st.HotSentChecked(); n != 5 {
		t.Fatalf("checked %d, want 5", n)
	}
	h.q.sentCount = 2 // a drop of 3
	h.purchase(1, 1e8)
	h.step()
	if n, _ := h.st.HotSentChecked(); n != 2 {
		t.Fatalf("checked %d after a small drop, want 2", n)
	}
	if st := h.rec(1).State; st != store.StateAccepted {
		t.Fatalf("purchase %q after a small reorg, want accepted", st)
	}
}

// A large drop is a node behind or a lost history: nothing is accepted or
// built, the checked index is kept, and the bot resumes once the node is back.
func TestHotGuardLargeDropBlocksAndKeepsChecked(t *testing.T) {
	h := newHarness(t)
	h.q.sentCount = 10
	h.step()
	h.q.sentCount = 6 // a drop of 4
	h.purchase(1, 1e8)
	h.step()
	h.step()
	if st := h.rec(1).State; st != store.StateSeen {
		t.Fatalf("purchase %q while the node is behind, want seen", st)
	}
	if n, _ := h.st.HotSentChecked(); n != 10 {
		t.Fatalf("checked %d, want 10 kept", n)
	}
	want := "the node reports 6 sent hot-account transactions, below the store's checked 10: the node is behind or its history was lost; not accepting or delivering until it catches up"
	if n := h.al.count(want); n != 1 {
		t.Fatalf("%d behind alerts, want 1: %q", n, h.al.msgs)
	}
	h.q.sentCount = 10
	h.step()
	if st := h.rec(1).State; st != store.StateAccepted {
		t.Fatalf("purchase %q once the node caught up, want accepted", st)
	}
}

// The guard's checked index belongs to one hot account: a new hot account
// restarts it at that account's count, keeping the acknowledgements.
func TestHotGuardRestartsForNewHotAccount(t *testing.T) {
	h := newHarness(t)
	h.q.sentCount = 40
	sweep := [32]byte{0x5e}
	if err := h.st.AckHotTx(sweep, "sweep"); err != nil {
		t.Fatal(err)
	}
	h.step()
	if a := h.st.HotSentAddress(); a != hex.EncodeToString(h.cfg.HotAddress.GetBytes()) {
		t.Fatalf("guard address %q, want the hot account", a)
	}
	h.cfg.HotAddress = addrOf(t, bytes.Repeat([]byte{0x78}, 20))
	h.q.sentCount, h.q.sentRecent = 2, [][32]byte{{0xc1}, {0xc2}}
	h.reopen()
	h.purchase(1, 1e8)
	h.step()
	if n := h.al.count("hot account changed: restored-store guard restarted for the new account"); n != 1 {
		t.Fatalf("%d hot-change alerts, want 1: %q", n, h.al.msgs)
	}
	if n, _ := h.st.HotSentChecked(); n != 2 {
		t.Fatalf("checked %d, want the new account's 2", n)
	}
	if a := h.st.HotSentAddress(); a != hex.EncodeToString(h.cfg.HotAddress.GetBytes()) {
		t.Fatalf("guard address %q, want the new hot account", a)
	}
	if !h.st.KnownHotTx(sweep) {
		t.Fatal("acknowledgement lost")
	}
	if st := h.rec(1).State; st != store.StateAccepted {
		t.Fatalf("purchase %q, want accepted", st)
	}
	h.step()
	if n := h.al.count("hot account changed"); n != 1 {
		t.Fatalf("hot-change alert repeated: %q", h.al.msgs)
	}
}

// A pending key registration from the hot account (amount 0, to itself or
// to the commitment marker) still blocks, but is named as such.
func TestPendingKeyRegistrationNamedAndBlocks(t *testing.T) {
	for _, to := range []common.Address{{}, common.RecoveryCommitAddress} {
		h := newHarness(t)
		if to == (common.Address{}) {
			to = h.cfg.HotAddress
		}
		reg := [32]byte{0x4e, to.ByteValue[0]}
		h.q.pending = []qwid.PendingTx{{Hash: reg, Sender: h.cfg.HotAddress, Recipient: to, Amount: 0, Pool: "main"}}
		h.purchase(1, 1e8)
		h.step()
		if st := h.rec(1).State; st != store.StateSeen {
			t.Fatalf("purchase %q with an unacked registration pending, want seen", st)
		}
		x := hex.EncodeToString(reg[:])
		if n := h.al.count("hot account key registration " + x + " pending: if you sent it, ack-hot-tx it"); n != 1 {
			t.Fatalf("%d registration alerts, want 1: %q", n, h.al.msgs)
		}
		if err := h.st.AckHotTx(reg, "spare registration"); err != nil {
			t.Fatal(err)
		}
		h.step()
		if st := h.rec(1).State; st != store.StateAccepted {
			t.Fatalf("purchase %q after the ack, want accepted", st)
		}
	}
	// A non-zero amount to the hot account itself is not a registration.
	h := newHarness(t)
	h.q.pending = []qwid.PendingTx{{Hash: [32]byte{0x4f}, Sender: h.cfg.HotAddress, Recipient: h.cfg.HotAddress, Amount: 1, Pool: "main"}}
	h.step()
	if h.al.count("key registration") != 0 || h.al.count("watchdog") != 1 {
		t.Fatalf("transfer named a registration: %q", h.al.msgs)
	}
}

// The guard's first write failing is fatal, like any store write.
func TestHotGuardStoreWriteErrorIsFatal(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	h := newHarness(t)
	h.q.sentCount = 3
	dir := filepath.Dir(h.path)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	err := h.e.Step()
	if err == nil || !IsFatal(err) || !strings.Contains(err.Error(), "hot sent index") {
		t.Fatalf("Step = %v, want a fatal hot-guard store error", err)
	}
}

// First run of the guard on a store that already holds accepted records (a
// store from before the guard): the guard starts at the chain's count, so
// history from before it is not checked - the runbook's "not protected" case.
// The accepted record is delivered once.
func TestHotGuardFirstRunWithAcceptedRecords(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.chain.finStatus = map[uint64]uint8{1: eth.StatusPending}
	h.step() // accepted, guard initialised at 0
	// Make it a pre-guard store: drop the guard state from the file.
	if err := h.st.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(h.path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	delete(raw, "HotSent")
	if b, err = json.Marshal(raw); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	h.q.sentCount, h.q.sentRecent = 7, [][32]byte{{0x01}}
	delete(h.chain.finStatus, 1)
	h.reopen()
	if _, ok := h.st.HotSentChecked(); ok {
		t.Fatal("guard state survived")
	}
	h.step()
	if n, ok := h.st.HotSentChecked(); !ok || n != 7 {
		t.Fatalf("checked %d, %v; want initialised at 7", n, ok)
	}
	if st := h.rec(1).State; st != store.StateSigned || h.b.calls != 1 {
		t.Fatalf("purchase %q, %d builds; want delivered once", st, h.b.calls)
	}
	if h.al.count("restored-store guard") != 0 {
		t.Fatalf("history before the guard flagged: %q", h.al.msgs)
	}
}

func TestFourteenDayWithdrawalBoundary(t *testing.T) {
	h := newHarness(t)
	h.chain.add(eth.Purchase{ID: 1, Qwid: buyerQwid, QwdAmount: 1e8, CreatedAt: h.chain.now})
	h.chain.now += int64(WithdrawalPeriod/time.Second) - 1
	h.step()
	if h.rec(1).State != store.StateSeen || h.b.calls != 0 {
		t.Fatal("early acceptance or delivery")
	}
	h.chain.now++
	h.step()
	if h.rec(1).State != store.StateAccepted {
		t.Fatal("purchase not accepted at day 14")
	}
	h.chain.now += 86400
	h.step()
	if h.b.calls != 0 {
		t.Fatal("new delivery after refund deadline")
	}
}

func TestSettledRefundSurvivesRestart(t *testing.T) {
	h := newHarness(t)
	for _, id := range []uint64{1, 2} {
		h.purchase(id, 500*1e8)
	}
	h.step()
	h.step()
	first := h.rec(1)
	for _, id := range []uint64{1, 2} {
		h.q.loc[h.rec(id).QwidTxHash] = qwid.LocSettled
	}
	h.q.height = 50 + qwid.EscrowDelayBlocks
	h.step()
	h.chain.status[1] = eth.StatusRefunded
	h.q.height += 6
	h.step()
	h.reopen()
	h.step()
	r := h.rec(1)
	if r.State != store.StateHalted || r.QwidTxHash != first.QwidTxHash || r.Note == "" || h.al.count("payment refunded after native delivery settled") != 1 {
		t.Fatalf("refund record %+v alerts %v", r, h.al.msgs)
	}
	if h.rec(2).State != store.StateConfirmed || len(h.chain.confirmed) != 1 || h.b.calls != 2 {
		t.Fatal("restart or refunded order disrupted the other delivery")
	}
}

func TestOtherFinalizedAcceptanceParksOrderBeforeSigning(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.step()
	h.chain.intents[1] = [32]byte{0x42}
	h.reopen()
	h.step()
	if h.rec(1).State != store.StateForeign || h.b.calls != 0 || len(h.q.broadcasts) != 0 {
		t.Fatal("delivered against another bot's acceptance")
	}
}

func TestWitnessOutageStopsBroadcastAndResumesSameDelivery(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.step()
	h.step()
	signed := h.rec(1)
	h.e.cfg.CheckDelivery = func(store.Record) error { return errors.New("witness offline") }
	if h.e.Step() == nil || len(h.q.broadcasts) != 1 {
		t.Fatal("signed delivery rebroadcast during witness outage")
	}
	h.e.cfg.CheckDelivery = nil
	h.step()
	if h.b.calls != 1 || len(h.q.broadcasts) != 2 || !bytes.Equal(h.q.broadcasts[1], signed.QwidTxBytes) {
		t.Fatal("restart of broadcast did not preserve the signed delivery")
	}
}
