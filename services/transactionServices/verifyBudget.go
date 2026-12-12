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
	"github.com/qwid-org/qwid-node/transactionsPool"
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
//
// The per-source budgets do not add up to a bound: every source behind its
// own address had its own (NP-H9). The node as a whole verifies at most
// gossipVerifyCeiling gossiped transactions per window (one fixed window for
// all sources), of which configuredVerifyReserve is kept for configured
// sources (tcpip.IsConfiguredSource: WHITELIST_IP, CLI peers, our own
// addresses - not the peers discovery made us dial, ruling R15): every other
// source draws on the rest, first come first served, within its own budget.
// The rest is 4 full blocks of new transactions per block interval; an
// honest network delivers at most one (duplicates cost nothing). There is no
// fair share among unconfigured sources: two of them spending their budgets
// early in a window keep every other unconfigured source's new transactions
// out for the rest of it - those still arrive through a configured peer or
// with their block.
var (
	gossipVerifyCeiling     = 3 * common.GossipVerifyBudget
	configuredVerifyReserve = common.GossipVerifyBudget
)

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
	// nodeVerifyWindow is the node-wide window (gossipVerifyCeiling).
	nodeVerifyWindow verifyWindow
	// configuredSource tells the reserve's sources; a variable for tests.
	configuredSource = tcpip.IsConfiguredSource
	// verifyBudgetNow is the budget's clock; a variable so a test can move it.
	verifyBudgetNow = time.Now
)

// takeVerifySlot spends one verification of src's budget and of the
// node-wide ceiling at now, reporting false when either is spent for its
// current window; configured: src may use the configured sources' reserve.
func takeVerifySlot(src [4]byte, configured bool, now time.Time) bool {
	verifyBudgetMutex.Lock()
	defer verifyBudgetMutex.Unlock()
	w, ok := verifyBudgets[src]
	if !ok {
		if len(verifyBudgets) >= maxVerifyBudgetSources {
			makeRoomForWindowLocked(verifyBudgets, now, common.GossipVerifyWindow)
		}
		w = &verifyWindow{start: now}
		verifyBudgets[src] = w
	} else if now.Sub(w.start) >= common.GossipVerifyWindow {
		w.start, w.used = now, 0
	}
	if w.used >= common.GossipVerifyBudget {
		return false
	}
	if now.Sub(nodeVerifyWindow.start) >= common.GossipVerifyWindow {
		nodeVerifyWindow.start, nodeVerifyWindow.used = now, 0
	}
	ceiling := gossipVerifyCeiling - configuredVerifyReserve
	if configured {
		ceiling = gossipVerifyCeiling
	}
	if nodeVerifyWindow.used >= ceiling {
		return false
	}
	w.used++
	nodeVerifyWindow.used++
	return true
}

// makeRoomForWindowLocked drops every window of table that period has
// expired, or else the oldest one. The caller holds the table's mutex.
func makeRoomForWindowLocked(table map[[4]byte]*verifyWindow, now time.Time, period time.Duration) {
	var oldest [4]byte
	var oldestStart time.Time
	found, expired := false, false
	for src, w := range table {
		if now.Sub(w.start) >= period {
			delete(table, src)
			expired = true
			continue
		}
		if !found || w.start.Before(oldestStart) {
			oldest, oldestStart, found = src, w.start, true
		}
	}
	if !expired && found {
		delete(table, oldest)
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
// one slot of its source's budget and of the node's ceiling per
// verification. Whether the source is configured is read once per frame.
func gossipSpend(addr [4]byte) func() bool {
	src := verifyBudgetSource(addr)
	configured := configuredSource(src)
	return func() bool { return takeVerifySlot(src, configured, verifyBudgetNow()) }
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
	logger.GetLogger().Printf("gossip verification budget: %d transaction(s) dropped unverified since the last report (a source spent its %d verifications in %s, or the node its %d, %d of them kept for configured peers; nobody charged)",
		verifyBudgetDropped.Swap(0), common.GossipVerifyBudget, common.GossipVerifyWindow, gossipVerifyCeiling, configuredVerifyReserve)
}

// R2-NETWORK-05: one st or bt answer is bounded (answerBudget), but a
// requester that reads fast enough to keep its send queue uncongested was
// answered every request the sync class's message rate let through - 100
// answers of MaxTxMessageBytes per 10 s, 7.2 GB a minute per source IP. Each
// source IP (verifyBudgetSource: every node id behind it; WHITELIST_IP and
// configured peers too) is now answered at most answerAllowance() bytes of
// bodies per answerAllowanceWindow, st and bt together: two batches' bodies
// (2 x transactionsPool.RunPayerBytes, 1.49 GB at the default schemes) a
// minute. An honest batch is at most one, which its requester asks for in
// 42 s at the pace of its body requests (500 hashes per 200 ms). The window
// is fixed, so up to twice the allowance across its edge; the allowance is
// checked before an answer is built and charged with what was built, so one
// answer (at most MaxTxMessageBytes, or one larger body) may cross it. Past
// it a request is skipped, nobody charged, logged once a minute; the
// requester asks again (bt: its missing-tx retry; st: a later sighting of the
// block, or sync).
const (
	answerAllowanceWindow     = time.Minute
	maxAnswerAllowanceSources = 4096
)

var (
	answerAllowance = func() int { return 2 * transactionsPool.RunPayerBytes() }

	answerAllowanceMutex sync.Mutex
	answerAllowances     = map[[4]byte]*verifyWindow{} // used: bytes answered
	// answerAllowanceNow is the allowance's clock; a variable for tests.
	answerAllowanceNow = time.Now

	answerAllowanceSkipped atomic.Int64
	answerAllowanceLastLog atomic.Int64 // unix nanoseconds
)

// answerAllowed reports whether src has allowance left in its window; a
// request it refuses is counted and logged at most once a minute.
func answerAllowed(src [4]byte) bool {
	now := answerAllowanceNow()
	answerAllowanceMutex.Lock()
	w, ok := answerAllowances[src]
	left := !ok || now.Sub(w.start) >= answerAllowanceWindow || w.used < answerAllowance()
	answerAllowanceMutex.Unlock()
	if left {
		return true
	}
	answerAllowanceSkipped.Add(1)
	last := answerAllowanceLastLog.Load()
	if now.UnixNano()-last >= int64(time.Minute) && answerAllowanceLastLog.CompareAndSwap(last, now.UnixNano()) {
		logger.GetLogger().Printf("st/bt answer allowance: %d request(s) skipped since the last report (a source was answered %d bytes in %s; nobody charged)",
			answerAllowanceSkipped.Swap(0), answerAllowance(), answerAllowanceWindow)
	}
	return false
}

// chargeAnswer counts n bytes answered to src. The table holds at most
// maxAnswerAllowanceSources windows: a new source finding it full drops the
// expired windows first, then the oldest one.
func chargeAnswer(src [4]byte, n int) {
	now := answerAllowanceNow()
	answerAllowanceMutex.Lock()
	defer answerAllowanceMutex.Unlock()
	w, ok := answerAllowances[src]
	if !ok {
		if len(answerAllowances) >= maxAnswerAllowanceSources {
			makeRoomForWindowLocked(answerAllowances, now, answerAllowanceWindow)
		}
		w = &verifyWindow{start: now}
		answerAllowances[src] = w
	} else if now.Sub(w.start) >= answerAllowanceWindow {
		w.start, w.used = now, 0
	}
	w.used += n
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
