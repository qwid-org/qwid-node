package syncServices

import (
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Missing-transaction request bookkeeping.
//
// A block whose transaction never arrives used to be re-requested on every
// sync round - twice a second, forever, with no record of WHICH hash was
// missing and no signal that the answer path is broken. This throttles the
// re-requests, names the hash in the log, and escalates: after a while the
// request goes to every live peer ahead (not just the batch sender), and the
// operator gets one loud line with the hash to grep for on the peer.
const (
	// missingTxRetryInterval is the minimum time between two bt requests for
	// the same hash. It must comfortably cover transferring AND processing a
	// full backlog: with tens of thousands of transactions in flight the
	// answers take a dozen seconds to arrive and be verified, and a 5s retry
	// re-requested hashes whose answers were still queued — the peer then sent
	// every batch again, the duplicate flood kept the receive loop pinned, and
	// block application starved on CPU (the "speeds up after Ctrl+C" symptom).
	missingTxRetryInterval = 30 * time.Second
	// missingTxEscalateAfter is how many unanswered requests it takes before
	// the request is broadcast to every live peer ahead and the operator is
	// pointed at the hash. 3 tries * 30s = ~1.5 min of silence.
	missingTxEscalateAfter = 3
	// missingTxRecycleAfter is how many unanswered requests it takes before
	// the transaction-topic connection to the unresponsive peer is torn down
	// and re-dialed. The bt requests demonstrably leave this node while
	// nothing comes back, which is the signature of a half-dead link: OUR
	// receive loop is fine, but the peer's send side points at a stale stream
	// (typically left over from our earlier restart). 2 tries * 30s = ~1 minute
	// of silence - a fresh dial replaces the peer's stale stream, and a healthy
	// fetch never goes a full minute without a single bx.
	missingTxRecycleAfter = 2
	// missingTxRecycleCooldown is how long a transaction-topic link the
	// missing-tx watchdog re-dialled is left alone (SYNC-RC1). The re-dial
	// already replaced any stale stream of the peer; what it cannot replace
	// is a slow path. A 500-body answer is ~3 MB: on a ~100 KB/s uplink it
	// takes half a minute, and a run of 2,500 missing bodies several
	// minutes. Recycling again at the next retry (30 s) threw away the answer
	// in flight and the paced requests still queued for the link, every
	// time, so a node on such a link never got the bodies of the header
	// above its tip (2026-12-14: stuck at height 65 for hours).
	missingTxRecycleCooldown = 3 * time.Minute
	// missingTxForget drops bookkeeping for hashes not asked about for this
	// long, so the map cannot grow without bound across a long sync.
	missingTxForget = 10 * time.Minute
)

type missingTxState struct {
	lastRequest time.Time
	tries       int
}

var (
	missingTxMutex sync.Mutex
	missingTx      = map[[common.HashLength]byte]missingTxState{}
	// fallbackMissing is the request bookkeeping of the peers' fallback
	// headers (the h+1 header requested on its signature and link alone),
	// one per peer, apart from missingTx (stage 2C task 9, fix round 1): a
	// peer's next fallback header replaces it, so fallback headers never take
	// places of the verified run's hashes. Entries exist only for peers whose
	// fallback slot was accepted (connected sync peers) and live only while
	// that slot stands and serves their header (fix round 4): replaced,
	// refused, dropped or applied, the entry goes (pruneFallbackLocked,
	// dropFallbackRequestsFor). An entry throttles header requests to its
	// own peer only (allowHeaderRequest), never the verified run's.
	fallbackMissing = map[[4]byte]fallbackRequest{}

	// ttRecycledAt is when the watchdog last re-dialled the
	// transaction-topic link of a peer key (missingTxRecycleCooldown).
	ttRecycledAt = map[[4]byte]time.Time{}
	// recycleTransactionLink re-dials a peer's transaction-topic link; a
	// variable so a test can count the re-dials.
	recycleTransactionLink = func(peer tcpip.PeerRef) bool {
		return tcpip.RecycleTopicConnection(tcpip.TransactionTopic, peer)
	}
)

// mayRecycleTransactionLink reports whether the watchdog may re-dial addr's
// transaction-topic link at now, and if so records the re-dial: not within
// missingTxRecycleCooldown of the previous one.
func mayRecycleTransactionLink(addr [4]byte, now time.Time) (bool, time.Duration) {
	missingTxMutex.Lock()
	defer missingTxMutex.Unlock()
	for k, at := range ttRecycledAt {
		if now.Sub(at) >= missingTxRecycleCooldown {
			delete(ttRecycledAt, k)
		}
	}
	if at, ok := ttRecycledAt[addr]; ok {
		return false, now.Sub(at)
	}
	ttRecycledAt[addr] = now
	return true, 0
}

// fallbackRequest throttles the body requests of one peer's fallback header.
// owner is the node id the entry's key belonged to when the entry was made
// (stage 3B, design section 5 item 4): once that handle is another node's, the
// entry is ignored and removed - it must not throttle, count or recycle the
// handle's new owner. Zero for a transport-IP key (never stale).
type fallbackRequest struct {
	header      common.Hash
	owner       common.Address
	missing     int
	lastRequest time.Time
	tries       int
}

// dueFallbackRequests returns the missing hashes of peer's fallback header
// when their next request is due (missingTxRetryInterval since the last for
// the same header), with the escalation and recycle signals of
// dueMissingTxRequests. A different header from peer, or another owner of
// its handle, starts afresh; a ref whose handle changed owner since it was
// captured makes no entry and nothing is due.
func dueFallbackRequests(peer tcpip.PeerRef, header common.Hash, missing [][]byte, now time.Time) (due, escalate [][]byte, recycle bool) {
	missingTxMutex.Lock()
	defer missingTxMutex.Unlock()
	pruneFallbackLocked()
	addr := peer.Key
	if peer.Stale() {
		return nil, nil, false
	}
	r := fallbackMissing[addr]
	if r.header != header || r.owner.ByteValue != peer.Owner.ByteValue {
		r = fallbackRequest{header: header, owner: peer.Owner}
	}
	r.missing = len(missing)
	if !r.lastRequest.IsZero() && now.Sub(r.lastRequest) < missingTxRetryInterval {
		fallbackMissing[addr] = r
		return nil, nil, false
	}
	r.lastRequest = now
	r.tries++
	fallbackMissing[addr] = r
	due = missing
	if r.tries%missingTxEscalateAfter == 0 {
		escalate = missing
	}
	return due, escalate, r.tries%missingTxRecycleAfter == 0
}

// dueMissingTxRequests returns the subset of hashes whose next request is due,
// advancing their counters. It also reports the hashes that just crossed the
// escalation threshold, and whether any hash has gone unanswered long enough
// that the link to the serving peer should be recycled.
//
// The bookkeeping holds at most common.MaxBatchBodies() hashes - one batch of
// full blocks (stage 2C task 9) - and one batch more, the floor, for hashes
// a configured server's batch listed (transactionServices.RunBodyFloor,
// NETWORK-02): other runs filling the shared part cannot refuse them. When
// it is full, entries whose body came in (their expectation consumed) or was
// forgotten make room first; hashes for which there is still no room are not
// requested this round - sync asks again later - and nothing in flight is
// evicted. A hash is due only when the expected-body set took it too
// (transactionServices.ExpectTxBodies, capped alike): an answer to anything
// else would be dropped as unsolicited.
func dueMissingTxRequests(hashes [][]byte, now time.Time) (due [][]byte, escalate [][]byte, recycle bool) {
	missingTxMutex.Lock()
	defer missingTxMutex.Unlock()

	for k, st := range missingTx {
		if now.Sub(st.lastRequest) > missingTxForget {
			delete(missingTx, k)
		}
	}

	limit := common.MaxBatchBodies()
	pruned := false
	added := 0 // candidates not yet in missingTx
	seen := make(map[[common.HashLength]byte]struct{}, min(len(hashes), limit))
	candidates := make([][]byte, 0, min(len(hashes), limit))
	for _, h := range hashes {
		if len(h) != common.HashLength {
			continue
		}
		var k [common.HashLength]byte
		copy(k[:], h)
		if _, dup := seen[k]; dup {
			continue
		}
		st, known := missingTx[k]
		if !st.lastRequest.IsZero() && now.Sub(st.lastRequest) < missingTxRetryInterval {
			continue
		}
		if !known && len(missingTx)+added >= limit {
			if !pruned {
				pruned = true
				for pk := range missingTx {
					// The run set alone: fallback slots, which any
					// registered key fills, never keep run entries
					// alive (stage 2C task 9, fix round 2).
					if !transactionServices.RunBodyExpected(pk[:]) {
						delete(missingTx, pk)
					}
				}
			}
			if n := len(missingTx) + added; n >= limit && (n >= 2*limit || !transactionServices.RunBodyFloor(h)) {
				continue
			}
		}
		if !known {
			added++
		}
		seen[k] = struct{}{}
		candidates = append(candidates, h)
	}
	// H5: the bx handler stores only bodies of hashes this node asked for.
	for _, h := range transactionServices.ExpectTxBodies(candidates) {
		var k [common.HashLength]byte
		copy(k[:], h)
		st := missingTx[k]
		st.lastRequest = now
		st.tries++
		missingTx[k] = st
		due = append(due, h)
		if st.tries%missingTxEscalateAfter == 0 {
			escalate = append(escalate, h)
		}
		if st.tries%missingTxRecycleAfter == 0 {
			recycle = true
		}
	}
	return due, escalate, recycle
}

// outstandingMissingTxCount reports how many transaction hashes of the
// verified run are currently being chased. Non-zero means a batch is waiting
// on its transactions - the moment when redundant header re-requests hurt
// the most, because every one of them makes the peer resend a multi-MB sh
// batch over the same link the bx answers need. Fallback requests are not
// counted: any registered key can make one, and it throttles only its own
// peer (fallbackRequestPending; fix round 4).
func outstandingMissingTxCount() int {
	missingTxMutex.Lock()
	defer missingTxMutex.Unlock()
	return len(missingTx)
}

// pruneFallbackLocked drops the fallback requests whose slot no longer
// stands or serves their header, and those whose handle belongs to another
// node than the one the request was made for (fallbackStaleLocked). The
// caller holds missingTxMutex.
func pruneFallbackLocked() {
	for p, r := range fallbackMissing {
		if fallbackStaleLocked(p, r) {
			delete(fallbackMissing, p)
		}
	}
}

// fallbackStaleLocked reports whether the fallback request r under p no
// longer stands: its handle changed owner (the slot is per source IP, so
// another node behind the same address can hold a slot serving the same
// header - only the owner tells), or its slot no longer serves its header.
// Takes the handle lock (tcpip) under missingTxMutex; tcpip never calls
// back into this package.
func fallbackStaleLocked(p [4]byte, r fallbackRequest) bool {
	return tcpip.PeerRef{Key: p, Owner: r.owner}.Stale() ||
		!transactionServices.FallbackSlotHolds(p, r.header)
}

// fallbackRequestPending reports whether addr's fallback header still waits
// for bodies - a reason to throttle header requests to addr alone. A request
// made for another owner of addr's handle is removed and throttles nothing.
func fallbackRequestPending(addr [4]byte) bool {
	missingTxMutex.Lock()
	defer missingTxMutex.Unlock()
	r, ok := fallbackMissing[addr]
	if !ok {
		return false
	}
	if fallbackStaleLocked(addr, r) {
		delete(fallbackMissing, addr)
		return false
	}
	return r.missing > 0
}

// dropFallbackRequestsFor drops the fallback requests of a header whose
// block was just applied.
func dropFallbackRequestsFor(header common.Hash) {
	missingTxMutex.Lock()
	defer missingTxMutex.Unlock()
	for p, r := range fallbackMissing {
		if r.header == header {
			delete(fallbackMissing, p)
		}
	}
}

// pendingBodyRequestCount is every hash being chased - the run's and the
// fallback headers' (tests and logs).
func pendingBodyRequestCount() int {
	missingTxMutex.Lock()
	defer missingTxMutex.Unlock()
	pruneFallbackLocked()
	n := len(missingTx)
	for _, r := range fallbackMissing {
		n += r.missing
	}
	return n
}

// clearMissingTx drops all bookkeeping once a sync round finds nothing
// missing, so a later re-miss starts a fresh escalation cycle.
func clearMissingTx() {
	missingTxMutex.Lock()
	defer missingTxMutex.Unlock()
	for k := range missingTx {
		delete(missingTx, k)
	}
	for p := range fallbackMissing {
		delete(fallbackMissing, p)
	}
	transactionServices.ClearExpectedTxBodies()
}

// dropMissingTxFor drops the run bookkeeping and run expectations of the
// transactions of a block just applied: they are included, nothing waits
// for them (stage 2C task 9, fix round 2).
func dropMissingTxFor(hashes []common.Hash) {
	if len(hashes) == 0 {
		return
	}
	bs := make([][]byte, 0, len(hashes))
	missingTxMutex.Lock()
	for _, h := range hashes {
		delete(missingTx, [common.HashLength]byte(h))
		bs = append(bs, h.GetBytes())
	}
	missingTxMutex.Unlock()
	transactionServices.ForgetExpectedTxBodies(bs)
}

// clearMissingTxFor drops the bookkeeping of the hashes one sync batch from
// addr lists, once that batch found nothing missing, and addr's fallback
// request: only what that batch registered. Other batches' requests stay in
// flight (stage 2C task 9, fix round 1 - a complete fallback header used to
// wipe every honest expectation).
func clearMissingTxFor(addr [4]byte, hashes [][]byte) {
	missingTxMutex.Lock()
	for _, h := range hashes {
		if len(h) == common.HashLength {
			delete(missingTx, [common.HashLength]byte(h))
		}
	}
	delete(fallbackMissing, addr)
	missingTxMutex.Unlock()
	transactionServices.ForgetExpectedTxBodies(hashes)
}

// configuredServer reports whether a batch's server addr (a peer handle or
// an address) is a configured source - WHITELIST_IP, a CLI peer, our own
// address: the run bodies its batches list may use the floor of the run's
// bounds (NETWORK-02). A variable for tests.
var configuredServer = func(addr [4]byte) bool {
	ip, ok := tcpip.RealIPForHandle(addr)
	return ok && tcpip.IsConfiguredSource(ip)
}

// requestMissingTxs sends bt requests for the hashes that are due to peer,
// spreading them over MaxNumberTransactionInChunk-sized chunks. Escalated
// hashes additionally go to every live peer ahead of us and are called out in
// the log - by hash - so the operator can grep the serving peer's log for what
// happened to the answer. A variable so a test can see where a request goes.
var requestMissingTxs = func(peer tcpip.PeerRef, hashes [][]byte, height int64) (requested int) {
	due, escalate, recycle := dueMissingTxRequests(hashes, time.Now())
	return sendBodyRequests(peer, due, escalate, recycle, height)
}

// rearmMissingTx makes the hashes due for a request at once, keeping their
// escalation count (AUD5-3A-7): their provisional bodies were dropped when
// their block failed on a signature, so the request that brought those
// bodies was answered - by the wrong body - and the next one must not wait
// out missingTxRetryInterval.
func rearmMissingTx(hashes [][]byte) {
	missingTxMutex.Lock()
	defer missingTxMutex.Unlock()
	for _, h := range hashes {
		if len(h) != common.HashLength {
			continue
		}
		k := [common.HashLength]byte(h)
		if st, ok := missingTx[k]; ok {
			st.lastRequest = time.Time{}
			missingTx[k] = st
		}
	}
}

// reRequestProvisional asks again for the bodies of a failed block's
// transactions whose signature failed and whose body was provisional
// (AUD5-3A-7, design section 6): block application deleted them without a
// ban; the expectation is put back and the request goes to a sync peer ahead
// of height (our tip) that is neither addr - the batch's server - nor a supplier
// of those bodies (ruling R17, the frame source recorded with each mark),
// taken in turn, never the highest claim first (otherSyncPeer). With no such
// peer: one other than addr (a supplier, when it is the only other), and
// with none at all addr itself - the request is never lost. It returns the
// hashes it asked for, which the caller leaves out of its own request to
// addr. server is addr with its owner as the sync handler captured it; the
// peer picked here is captured (tcpip.RefOf) when it is picked. payer is the
// failed block's producing account, which the bodies are charged to
// (NETWORK-02).
func reRequestProvisional(server tcpip.PeerRef, sigErr *blocks.TxSignatureError, payer int, height int64) [][]byte {
	if sigErr == nil {
		return nil
	}
	addr := server.Key
	var hashes [][]byte
	exclude := map[[4]byte]bool{addr: true}
	for _, h := range sigErr.Hashes {
		if supplier, ok := transactionsPool.PoolsTx.ProvisionalSupplier(h); ok {
			hashes = append(hashes, h)
			exclude[supplier] = true
		}
	}
	if len(hashes) == 0 {
		return nil
	}
	other, ok := otherSyncPeer(height, exclude)
	if !ok {
		other, ok = otherSyncPeer(height, map[[4]byte]bool{addr: true})
	}
	peer := server
	if ok {
		peer = tcpip.RefOf(other)
	}
	rearmMissingTx(hashes)
	transactionServices.ListRunBodies(payer, configuredServer(addr), hashes)
	logger.GetLogger().Printf("%d transaction body(ies) of a failed block were provisional and failed their signature - dropped without a ban, asking %s again, first: %x",
		len(hashes), tcpip.PeerLabel(peer.Key), hashes[0][:8])
	requestMissingTxs(peer, hashes, height)
	return hashes
}

// requestFallbackTxs is requestMissingTxs for the missing bodies of peer's
// fallback header, whose expectations its fallback slot holds.
func requestFallbackTxs(peer tcpip.PeerRef, header common.Hash, missing [][]byte, height int64) (requested int) {
	due, escalate, recycle := dueFallbackRequests(peer, header, missing, time.Now())
	return sendBodyRequests(peer, due, escalate, recycle, height)
}

// sendBodyRequests sends the due bt requests (see requestMissingTxs). peer is
// the key the caller remembered with its owner then: a recycle it asks for
// acts only while the key is still that node's (tcpip.RecycleTopicConnection);
// the requests themselves name hashes, which any peer can serve.
func sendBodyRequests(peer tcpip.PeerRef, due, escalate [][]byte, recycle bool, height int64) (requested int) {
	if len(due) == 0 {
		return 0
	}
	addr := peer.Key
	// The batch server (known from the sync topic) does not necessarily hold a
	// transaction-topic link with us - and a targeted send without a connection
	// is silently dropped in LoopSend, so the request would evaporate and the
	// fetch would starve with no error anywhere. Transactions are served by
	// hash, so ANY peer with a transaction-topic connection can answer; fall
	// back to one when the server has none.
	if !tcpip.HasConnection(tcpip.TransactionTopic, addr) {
		fallback := addr
		for topicip := range tcpip.GetPeersConnected(tcpip.TransactionTopic) {
			var ip [4]byte
			copy(ip[:], topicip[2:])
			if tcpip.IsSelfIP(ip) {
				continue
			}
			fallback = ip
			break
		}
		if fallback == addr {
			logger.GetLogger().Printf("cannot request %d missing transaction(s): batch server %s has no "+
				"transaction-topic link and no other transaction-topic peer is connected - asking discovery to dial it",
				len(due), tcpip.PeerLabel(addr))
			// No TT link anywhere means nothing will ever answer these requests.
			// Recycling a connection that does not exist just pushes a reconnect
			// notification for (TT, addr), so discovery dials the batch server.
			tcpip.RecycleTopicConnection(tcpip.TransactionTopic, peer)
			return 0
		}
		logger.GetLogger().Printf("batch server %s has no transaction-topic link - requesting %d missing transaction(s) from %s instead",
			tcpip.PeerLabel(addr), len(due), tcpip.PeerLabel(fallback))
		peer = tcpip.RefOf(fallback)
		addr = fallback
	}
	logger.GetLogger().Printf("Sync incomplete - requesting %d missing transaction(s) from %s, first: %x",
		len(due), tcpip.PeerLabel(addr), due[0][:8])

	paceBodyRequests(addr, due)

	maxChunk := common.MaxNumberTransactionInChunk

	if len(escalate) > 0 {
		targets, _ := peersAhead(height)
		others := make([]peerTarget, 0, len(targets))
		for _, t := range targets {
			if t.addr != addr {
				others = append(others, t)
			}
		}
		// One summary line, not one line per hash: at high TPS thousands of
		// hashes cross the escalation threshold in the same round, and writing
		// a log line for each (to stdout AND the log file) took longer than
		// the requests themselves and drowned everything else in the log.
		logger.GetLogger().Printf("%d missing tx(s) still unanswered after %d+ requests to %s - "+
			"asking %d other peer(s); first: %x (grep the peer's log for 'bt'/'bx' lines)",
			len(escalate), missingTxEscalateAfter, tcpip.PeerLabel(addr), len(others), escalate[0][:8])
		for _, t := range others {
			for i := 0; i < len(escalate); i += maxChunk {
				end := i + maxChunk
				if end > len(escalate) {
					end = len(escalate)
				}
				sendGT(t.addr, escalate[i:end], "bt")
			}
		}
	}

	// A minute of one-way silence: our bt requests leave (Send would log
	// otherwise) and no bx ever comes back, while the sync topic to the same
	// peer keeps working. That is a half-dead transaction link - typically the
	// peer's send side holds a stale stream from before our restart - and only
	// a fresh dial can replace it.
	if recycle {
		// "No completed bx" is not the same as "dead link". A 500-tx answer is
		// ~3MB, and over a slow uplink it takes longer to arrive than this
		// watchdog's silence threshold - recycling then destroys the very
		// transfer being waited for, every time, and the fetch never completes.
		// Bytes still flowing on the topic mean the answer is in flight: hold.
		now := time.Now()
		if d, ok := tcpip.SinceLastInbound(tcpip.TransactionTopic, addr); ok && d < missingTxRetryInterval {
			logger.GetLogger().Printf("no complete bx from %s yet, but data is flowing (last bytes %s ago) - "+
				"a large answer is in flight, not recycling", tcpip.PeerLabel(addr), d.Truncate(time.Second))
		} else if ok, ago := mayRecycleTransactionLink(addr, now); !ok {
			logger.GetLogger().Printf("no bx answers from %s yet, but its transaction-topic link was re-dialled %s ago - "+
				"waiting up to %s for answers on it, not recycling", tcpip.PeerLabel(addr), ago.Truncate(time.Second), missingTxRecycleCooldown)
		} else {
			logger.GetLogger().Printf("no bx answers from %s for ~1 minute - recycling the transaction-topic connection", tcpip.PeerLabel(addr))
			if !recycleTransactionLink(peer) {
				missingTxMutex.Lock()
				if ttRecycledAt[addr] == now {
					delete(ttRecycledAt, addr)
				}
				missingTxMutex.Unlock()
			}
		}
	}
	return len(due)
}

// sendGT sends a bt request (a variable so tests can watch the requests).
var sendGT = transactionServices.SendGT

// bodyPaceInterval paces bt requests: one chunk of MaxNumberTransactionInChunk
// hashes per interval and destination, 5 a second (~2500 tx/s). The ceiling
// is the peer's per-IP sync-class message budget (MessageRateLimit per
// MessageRateWindowSeconds = 10 msgs/s), shared with hi/gh/sh - 5 bt
// requests a second leave half the budget for those. The previous 100-tx
// chunks at one per 500ms capped recovery at 200 tx/s, which a network doing
// 100 TPS could never catch up through.
const bodyPaceInterval = 200 * time.Millisecond

// bodyPacer queues bt requests per destination; one goroutine per
// destination sends them at the pace above, outside syncProcessMutex
// (R2-NETWORK-07: the sh handler used to sleep between chunks while holding
// it - 1.8 s for one full header, 42 s for a verified run of 21 full
// blocks). One sender per destination keeps the rate rule in one place.
var bodyPacer = struct {
	sync.Mutex
	queues map[[4]byte]*pacerQueue
	wg     sync.WaitGroup
}{queues: map[[4]byte]*pacerQueue{}}

type pacerQueue struct {
	hashes [][]byte
	queued map[string]struct{}
}

// paceBodyRequests queues due for addr, skipping hashes already queued and
// any beyond MaxBatchBodies (the 30 s missing-tx retry asks again), and
// starts addr's sender if none runs.
func paceBodyRequests(addr [4]byte, due [][]byte) {
	bodyPacer.Lock()
	defer bodyPacer.Unlock()
	q, running := bodyPacer.queues[addr]
	if !running {
		q = &pacerQueue{queued: map[string]struct{}{}}
		bodyPacer.queues[addr] = q
	}
	for _, h := range due {
		if len(q.hashes) >= common.MaxBatchBodies() {
			break
		}
		if _, dup := q.queued[string(h)]; dup {
			continue
		}
		q.queued[string(h)] = struct{}{}
		q.hashes = append(q.hashes, h)
	}
	if !running {
		bodyPacer.wg.Add(1)
		go runBodyPacer(addr, q)
	}
}

// runBodyPacer sends addr's queue a chunk per bodyPaceInterval until it is
// empty; a destination that lost its transaction-topic link drops its
// queue, as a failed send did.
func runBodyPacer(addr [4]byte, q *pacerQueue) {
	defer bodyPacer.wg.Done()
	for {
		bodyPacer.Lock()
		if len(q.hashes) == 0 || !tcpip.HasConnection(tcpip.TransactionTopic, addr) {
			delete(bodyPacer.queues, addr)
			bodyPacer.Unlock()
			return
		}
		chunk := q.hashes[:min(len(q.hashes), common.MaxNumberTransactionInChunk)]
		q.hashes = q.hashes[len(chunk):]
		for _, h := range chunk {
			delete(q.queued, string(h))
		}
		bodyPacer.Unlock()
		sendGT(addr, chunk, "bt")
		time.Sleep(bodyPaceInterval)
	}
}
