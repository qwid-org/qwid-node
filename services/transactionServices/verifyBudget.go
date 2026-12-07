package transactionServices

import (
	"bytes"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/tcpip"
)

// Cheap-work limits of the transaction topic (AUD5-3A-10, design section 8).
//
// LEDGER-08: a gossiped transaction costs this node a post-quantum signature
// verification before anything shows whether it is worth one, and a frame
// carries up to MaxTransactionsPerBlock of them. Each SOURCE - transport IP,
// so every node id and connection behind one address shares it - may cost
// at most common.GossipVerifyBudget verifications per
// common.GossipVerifyWindow. Only transactions this node does not already
// hold count (admitToPool spends a slot after its de-duplication), so
// re-gossip of known transactions is free and an honest relay of a full
// block's worth of new ones every block interval stays well inside it. A
// frame past the budget is dropped unverified from that point, without a
// penalty and without a mark: honest relays send each hash once (the seen
// set of broadcastTransactionsMsgInLoop), so a dropped transaction is missing
// from our pool - and not relayed on by us - unless another source sends it,
// until a block includes it; that block's bodies then come through st/bt,
// outside the budget (no effect on liveness or consensus). The window is
// fixed, not sliding: a source may spend up to twice the budget across a
// window edge. The budget applies to every source alike - WHITELIST_IP and
// operator-chosen peers included - since it is no penalty and honest load
// never reaches it. Solicited bodies (bx/bz answers, expected st answers)
// and RPC TRAN are outside it.

// maxVerifyBudgetSources bounds the table of budget windows. A new source
// finding it full drops the expired windows first, then the oldest one.
const maxVerifyBudgetSources = 4096

// verifyWindow is one source's budget window: its start and the
// verifications spent in it.
type verifyWindow struct {
	start time.Time
	used  int
}

var (
	verifyBudgetMutex sync.Mutex
	verifyBudgets     = map[[4]byte]*verifyWindow{}
	// verifyBudgetNow is the budget's clock; a variable so a test can move it.
	verifyBudgetNow = time.Now
)

// takeVerifySlot spends one verification of src's budget at now, reporting
// false when the budget of its current window is spent.
func takeVerifySlot(src [4]byte, now time.Time) bool {
	verifyBudgetMutex.Lock()
	defer verifyBudgetMutex.Unlock()
	w, ok := verifyBudgets[src]
	if !ok {
		if len(verifyBudgets) >= maxVerifyBudgetSources {
			makeRoomForVerifyWindowLocked(now)
		}
		w = &verifyWindow{start: now}
		verifyBudgets[src] = w
	} else if now.Sub(w.start) >= common.GossipVerifyWindow {
		w.start, w.used = now, 0
	}
	if w.used >= common.GossipVerifyBudget {
		return false
	}
	w.used++
	return true
}

// makeRoomForVerifyWindowLocked drops every expired window, or else the
// oldest one. The caller holds verifyBudgetMutex.
func makeRoomForVerifyWindowLocked(now time.Time) {
	var oldest [4]byte
	var oldestStart time.Time
	found := false
	for src, w := range verifyBudgets {
		if now.Sub(w.start) >= common.GossipVerifyWindow {
			delete(verifyBudgets, src)
			continue
		}
		if !found || w.start.Before(oldestStart) {
			oldest, oldestStart, found = src, w.start, true
		}
	}
	if len(verifyBudgets) >= maxVerifyBudgetSources && found {
		delete(verifyBudgets, oldest)
	}
}

// verifyBudgetSourceCount is the number of windows held (for the bound's
// test).
func verifyBudgetSourceCount() int {
	verifyBudgetMutex.Lock()
	defer verifyBudgetMutex.Unlock()
	return len(verifyBudgets)
}

// verifyBudgetSource is the source a frame from addr is budgeted under: the
// transport IP behind a peer handle (all node ids behind one address share
// it), the address itself otherwise.
func verifyBudgetSource(addr [4]byte) [4]byte {
	if src, ok := tcpip.RealIPForHandle(addr); ok {
		return src
	}
	return addr
}

// gossipSpend is the spend function admitToPool takes for gossip from addr:
// one slot of its source's budget per verification.
func gossipSpend(addr [4]byte) func() bool {
	src := verifyBudgetSource(addr)
	return func() bool { return takeVerifySlot(src, verifyBudgetNow()) }
}

// verifyBudgetLogInterval bounds the budget's summary line to one a minute.
const verifyBudgetLogInterval = time.Minute

var (
	verifyBudgetDropped atomic.Int64 // transactions dropped unverified since the last line
	verifyBudgetLastLog atomic.Int64 // unix nanoseconds
)

// noteVerifyBudgetDrop counts n gossiped transactions dropped unverified and
// logs the total at most once a minute.
func noteVerifyBudgetDrop(n int) {
	verifyBudgetDropped.Add(int64(n))
	now := time.Now().UnixNano()
	last := verifyBudgetLastLog.Load()
	if now-last < int64(verifyBudgetLogInterval) || !verifyBudgetLastLog.CompareAndSwap(last, now) {
		return
	}
	logger.GetLogger().Printf("gossip verification budget: %d transaction(s) dropped unverified since the last report (a source spent %d verifications in %s; nobody charged)",
		verifyBudgetDropped.Swap(0), common.GossipVerifyBudget, common.GossipVerifyWindow)
}

// capBodyRequest keeps the first common.MaxHashesPerBodyRequest hashes of an
// st or bt request, counted over all its fields in key order, and reports
// whether it named more (NETWORK-02 residual). The message decoder already
// refuses a message of more than MaxTransactionsPerBlock items, so today
// this only holds the bound should the decoder's ever rise.
func capBodyRequest(req map[[2]byte][][]byte) (map[[2]byte][][]byte, bool) {
	keys := make([][2]byte, 0, len(req))
	total := 0
	for k, v := range req {
		keys = append(keys, k)
		total += len(v)
	}
	if total <= common.MaxHashesPerBodyRequest {
		return req, false
	}
	sort.Slice(keys, func(i, j int) bool { return bytes.Compare(keys[i][:], keys[j][:]) < 0 })
	out := make(map[[2]byte][][]byte, len(req))
	left := common.MaxHashesPerBodyRequest
	for _, k := range keys {
		v := req[k]
		if len(v) > left {
			v = v[:left]
		}
		left -= len(v)
		if len(v) > 0 {
			out[k] = v
		}
	}
	return out, true
}
