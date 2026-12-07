package syncServices

import (
	"bytes"
	"math/rand"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/message"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// sampleIPs returns up to n distinct entries of ips chosen at random (all of ips
// if len(ips) <= n). Preserves peer discovery without revealing the full peer set
// in any single 'hi' message. NP-M14.
func sampleIPs(ips [][]byte, n int) [][]byte {
	if len(ips) <= n {
		return ips
	}
	perm := rand.Perm(len(ips))[:n]
	out := make([][]byte, 0, n)
	for _, i := range perm {
		out = append(out, ips[i])
	}
	return out
}

// localGenesisHash is the hash of this node's block 0, the fingerprint of the
// chain it belongs to. Read once at startup: it cannot change while the process
// lives, and re-reading it per message would put a database read on the path of
// every 'hi'.
//
// It is read from the database rather than derived from the genesis config,
// because genesis.CreateBlockFromGenesis stores public keys as a side effect and
// so cannot be used to merely compute what our genesis hash would be.
var localGenesisHash []byte

// initLocalGenesisHash loads block 0's hash. Safe at this point in startup:
// cmd/mining/main.go creates the genesis block before it starts this service.
func initLocalGenesisHash() {
	h, err := blocks.LoadHashOfBlock(0)
	if err != nil {
		logger.GetLogger().Fatalf("cannot read the genesis block hash, refusing to start the sync service: %v", err)
		return
	}
	localGenesisHash = h
	logger.GetLogger().Printf("genesis block hash: %x", h)
}

func InitSyncService() {
	initLocalGenesisHash()
	services.SendMutexSync.Lock()
	services.SendChanSync = make(chan []byte, 100)

	services.SendMutexSync.Unlock()
	startPublishingSyncMsg()
	time.Sleep(time.Second)
	go sendSyncMsgInLoop()
}

func generateSyncMsgHeight() []byte {
	h := common.GetHeight()
	bm := message.BaseMessage{
		Head:    []byte("hi"),
		ChainID: common.GetChainID(),
	}
	n := message.TransactionsMessage{
		BaseMessage:       bm,
		TransactionsBytes: map[[2]byte][][]byte{},
	}
	n.TransactionsBytes[[2]byte{'L', 'H'}] = [][]byte{common.GetByteInt64(h)}
	lastBlockHash, err := blocks.LoadHashOfBlock(h)
	if err != nil {
		logger.GetLogger().Printf("generateSyncMsgHeight: Can not load hash for block %d: %v", h, err)
		return []byte("")
	}
	n.TransactionsBytes[[2]byte{'L', 'B'}] = [][]byte{lastBlockHash}

	// GB names the chain we are on. ChainID (int16) only says "some QWID chain";
	// two networks started from different genesis configs share it. The genesis
	// hash covers the whole genesis.json - parameters and staking allocation -
	// through the config digest in the genesis StateRoot (S9-01).
	n.TransactionsBytes[[2]byte{'G', 'B'}] = [][]byte{localGenesisHash}

	// NP-M14: share only a bounded random subset of connected peers, so no single
	// 'hi' message discloses the full topology, while peer discovery still works.
	peers := sampleIPs(tcpip.GetIPsConnected(), common.MaxPeersSharedInHi)

	n.TransactionsBytes[[2]byte{'P', 'P'}] = peers
	nb := n.GetBytes()
	return nb
}

// headerRequestRange is the [bHeight, eHeight] span a get-headers request for
// height asks for, given our current height.
func headerRequestRange(height int64) (int64, int64) {
	eHeight := height
	h := common.GetHeight()
	s2p := height - h + 1
	if s2p > common.NumberOfHashesInBucket {
		s2p = common.NumberOfHashesInBucket
	}
	bHeight := height - s2p
	if bHeight < 2 {
		bHeight = 0
	}
	if bHeight > h {
		bHeight = h
		eHeight = h + s2p
		if eHeight > height {
			eHeight = height
		}
	}
	return bHeight, eHeight
}

func generateSyncMsgGetHeaders(height int64) []byte {
	if height <= 0 {
		return nil
	}
	bHeight, eHeight := headerRequestRange(height)
	return generateSyncMsgGetHeadersRange(bHeight, eHeight)
}

func generateSyncMsgGetHeadersRange(bHeight, eHeight int64) []byte {
	bm := message.BaseMessage{
		Head:    []byte("gh"),
		ChainID: common.GetChainID(),
	}
	n := message.TransactionsMessage{
		BaseMessage:       bm,
		TransactionsBytes: map[[2]byte][][]byte{},
	}
	n.TransactionsBytes[[2]byte{'B', 'H'}] = [][]byte{common.GetByteInt64(bHeight)}
	n.TransactionsBytes[[2]byte{'E', 'H'}] = [][]byte{common.GetByteInt64(eHeight)}
	nb := n.GetBytes()
	return nb
}

func generateSyncMsgSendHeaders(bHeight int64, height int64) []byte {
	if height < 0 {
		logger.GetLogger().Println("height cannot be smaller than 0")
		return []byte{}
	}
	h := common.GetHeight()
	if height > h {
		logger.GetLogger().Println("Warning: height cannot be larger than last height")
		height = h
	}
	if bHeight < 0 || bHeight > height {
		logger.GetLogger().Println("starting height cannot be smaller than 0")
		return []byte{}
	}
	bm := message.BaseMessage{
		Head:    []byte("sh"),
		ChainID: common.GetChainID(),
	}
	n := message.TransactionsMessage{
		BaseMessage:       bm,
		TransactionsBytes: map[[2]byte][][]byte{},
	}
	indices := [][]byte{}
	blcks := [][]byte{}
	for i := bHeight; i <= height; i++ {
		indices = append(indices, common.GetByteInt64(i))
		block, err := blocks.LoadBlock(i)
		if err != nil {
			logger.GetLogger().Printf("generateSyncMsgSendHeaders: failed to load block %d: %v", i, err)
			return []byte{}
		}
		blcks = append(blcks, block.GetBytes())
	}
	n.TransactionsBytes[[2]byte{'I', 'H'}] = indices
	n.TransactionsBytes[[2]byte{'H', 'V'}] = blcks
	nb := n.GetBytes()
	return nb
}

func SendHeaders(addr [4]byte, bHeight int64, height int64) {
	n := generateSyncMsgSendHeaders(bHeight, height)
	if len(n) == 0 {
		return
	}
	if !Send(addr, n) {
		logger.GetLogger().Printf("SendHeaders: could not send to %v", addr)
	}
}

// headerRequestMinInterval bounds how often ONE peer is asked for headers.
//
// 'hi' messages pile up in the receive queue behind a multi-second batch apply
// (the queue keeps filling while syncProcessMutex is held), and each one used
// to trigger its own header request - ~90 requests fired in a single second.
// That salvo tripped the peer's per-IP message rate limiter, which reduced
// trust and banned this node, so its 'hi' stopped arriving, every claim
// expired, and sync died precisely after it had sped up. One request a second
// is plenty: applying the answered batch takes far longer than that anyway.
const headerRequestMinInterval = time.Second

// headerRequestFetchingInterval throttles header requests while missing
// transactions are being fetched. Every request makes the peer resend the
// full multi-MB sh batch for the SAME range (requests are anchored at our
// height), and at one per second those redundant batches saturated the link
// the bx transaction answers needed - the fetch could never finish before the
// next batch flood. One refresh per 15s keeps the retry path alive at ~1/15th
// of the bandwidth cost.
const headerRequestFetchingInterval = 15 * time.Second

// headerRequestMark is the throttle's entry for one peer: when it was last
// asked, the node id its key belonged to then (a handle may be handed to
// another node, whose first request the old mark must not delay; stage 3B
// task 7), and the mark's own number, so a release undoes only its own mark.
type headerRequestMark struct {
	at    time.Time
	owner common.Address
	seq   uint64
}

var (
	lastHeaderRequest      = map[[4]byte]headerRequestMark{}
	lastHeaderRequestMutex sync.Mutex
	// headerRequestMarkSeq numbers the marks of both throttles, so a
	// release recognises its own mark.
	headerRequestMarkSeq atomic.Uint64
)

// sameOwner reports whether two node ids captured for one key are the same
// node (the zero address for a transport-IP key).
func sameOwner(a, b common.Address) bool {
	return a.ByteValue == b.ByteValue
}

// allowHeaderRequest reports whether a header request to addr may go out now
// and, if so, arms the throttle at once (concurrent callers cannot both
// send) and returns release, which puts back the previous entry when the
// request's frame was not queued (stage 3B design section 5 item 7; ruling
// R6: reserve-then-release) - release undoes only this call's mark. A mark
// left by another owner of addr's handle is treated as absent. Bounded by the
// peer keys, so the map cannot grow without bound.
func allowHeaderRequest(addr [4]byte) (release func(), ok bool) {
	interval := headerRequestMinInterval
	// The run's missing bodies throttle every peer; a fallback header's
	// only its own peer's (fix round 4).
	if outstandingMissingTxCount() > 0 || fallbackRequestPending(addr) {
		interval = headerRequestFetchingInterval
	}
	owner := tcpip.RefOf(addr).Owner // before the lock: takes handleMutex
	lastHeaderRequestMutex.Lock()
	defer lastHeaderRequestMutex.Unlock()
	prev, had := lastHeaderRequest[addr]
	if had && !sameOwner(prev.owner, owner) {
		had = false // another node's mark: absent for this one
	}
	if had && time.Since(prev.at) < interval {
		return func() {}, false
	}
	mark := headerRequestMark{at: time.Now(), owner: owner, seq: headerRequestMarkSeq.Add(1)}
	lastHeaderRequest[addr] = mark
	return func() {
		lastHeaderRequestMutex.Lock()
		defer lastHeaderRequestMutex.Unlock()
		if cur, ok := lastHeaderRequest[addr]; !ok || cur.seq != mark.seq {
			return // a later request re-armed it meanwhile
		}
		if had {
			lastHeaderRequest[addr] = prev
		} else {
			delete(lastHeaderRequest, addr)
		}
	}, true
}

// SendGetHeaders asks addr for the headers up to height and reports whether
// the request was queued (and so recorded).
func SendGetHeaders(addr [4]byte, height int64) bool {
	if height <= 0 {
		return false
	}
	bHeight, eHeight := headerRequestRange(height)
	return sendGetHeadersRange(addr, bHeight, eHeight)
}

func sendGetHeadersRange(addr [4]byte, bHeight, eHeight int64) bool {
	release, ok := allowHeaderRequest(addr)
	if !ok {
		return false
	}
	if !sendHeaderRequest(addr, bHeight, eHeight, false) {
		release() // nothing went out: the next round may ask at once
		return false
	}
	return true
}

// Fork-resolution header requests have a limiter of their own. They used to
// share allowHeaderRequest with the routine sync request, which every round
// sends first - so the request for the earlier headers that locate the fork
// point was always the one refused, and a node left on a minority branch
// asked forever and never rejoined the network (audit F3-01).
//
// A request that reaches deeper than the previous one to the same peer is a
// step of the walk back to the fork point and is never throttled: each answer
// either shows the fork point or asks for the next 21 headers below. The 1 s
// interval used to refuse the second step, the next routine batch restarted
// the walk from the top, and a fork deeper than two steps (42 blocks) was
// never resolved (audit F3-06). Repeats and shallower requests stay limited.
type forkRequestMark struct {
	at    time.Time
	from  int64
	owner common.Address // as in headerRequestMark
	seq   uint64
}

var (
	lastForkHeaderRequest      = map[[4]byte]forkRequestMark{}
	lastForkHeaderRequestMutex sync.Mutex
)

// allowForkHeaderRequest is allowHeaderRequest for fork-resolution requests:
// it arms the fork limiter and returns release, which puts back the previous
// entry when the request's frame was not queued.
func allowForkHeaderRequest(addr [4]byte, from int64) (release func(), ok bool) {
	owner := tcpip.RefOf(addr).Owner // before the lock: takes handleMutex
	lastForkHeaderRequestMutex.Lock()
	defer lastForkHeaderRequestMutex.Unlock()
	now := time.Now()
	prev, had := lastForkHeaderRequest[addr]
	if had && !sameOwner(prev.owner, owner) {
		had = false // another node's mark: absent for this one
	}
	if had && now.Sub(prev.at) < headerRequestMinInterval && from >= prev.from {
		return func() {}, false
	}
	mark := forkRequestMark{at: now, from: from, owner: owner, seq: headerRequestMarkSeq.Add(1)}
	lastForkHeaderRequest[addr] = mark
	return func() {
		lastForkHeaderRequestMutex.Lock()
		defer lastForkHeaderRequestMutex.Unlock()
		if cur, ok := lastForkHeaderRequest[addr]; !ok || cur.seq != mark.seq {
			return
		}
		if had {
			lastForkHeaderRequest[addr] = prev
		} else {
			delete(lastForkHeaderRequest, addr)
		}
	}, true
}

// enqueueHeaderRequest queues a header request for addr synchronously and
// reports whether the frame entered addr's send queue (stage 3B design
// section 5 item 7): a request is recorded only when it did, so a dropped
// frame neither waits out the pacing interval nor leaves a record. A
// variable so tests can see and refuse the frames.
var enqueueHeaderRequest = func(addr [4]byte, msg []byte) bool {
	return tcpip.EnqueueUnicast(tcpip.SyncTopic, addr, msg)
}

// sendForkHeaderRequest asks addr for the headers that locate a fork point.
// ev is what the peer has shown of its branch so far; it comes back with the
// answer (takeHeaderRequestWithEvidence), which by itself lies at or below
// our height (audit 2026-12-04 H2).
func sendForkHeaderRequest(addr [4]byte, bHeight, eHeight int64, ev *branchEvidence) {
	release, ok := allowForkHeaderRequest(addr, bHeight)
	if !ok {
		return
	}
	owner := tcpip.RefOf(addr).Owner // the node the frame is queued for
	if !enqueueHeaderRequest(addr, generateSyncMsgGetHeadersRange(bHeight, eHeight)) {
		release()
		logger.GetLogger().Printf("could not queue a get-headers request to %s", tcpip.PeerLabel(addr))
		return
	}
	addHeaderRequest(addr, headerRequest{from: bHeight, to: eHeight, at: time.Now(), fork: true, evidence: ev, owner: owner})
}

// sendHeaderRequest queues a header request and records it only if it was
// queued; it reports which. The record is written after the frame is queued:
// an answer cannot come back before the peer has read the frame.
func sendHeaderRequest(addr [4]byte, bHeight, eHeight int64, fork bool) bool {
	owner := tcpip.RefOf(addr).Owner // the node the frame is queued for
	if !enqueueHeaderRequest(addr, generateSyncMsgGetHeadersRange(bHeight, eHeight)) {
		logger.GetLogger().Printf("could not queue a get-headers request to %s", tcpip.PeerLabel(addr))
		return false
	}
	addHeaderRequest(addr, headerRequest{from: bHeight, to: eHeight, at: time.Now(), fork: fork, owner: owner})
	return true
}

// Outstanding header requests, per peer. An "sh" batch is acted on only as the
// answer to one of these (S2-01): an unsolicited batch could otherwise make the
// node rewind and delete blocks on the say-so of any connected peer.
type headerRequest struct {
	from, to int64
	at       time.Time
	// fork marks a request for headers below our tip that locate a fork
	// point. Its answer lies entirely at or below our height, so it must not
	// meet the "shorter other chain" rejection a routine batch does.
	fork bool
	// evidence is what the peer showed of its branch in the batch that
	// caused a fork request (nil for others).
	evidence *branchEvidence
	// owner is the node id addr belonged to when the request was queued
	// (the zero address for a transport-IP key): once the handle is another
	// node's the record is absent and removed (stage 3B task 7), so the new
	// owner's sh is not taken for the answer to a request it never got.
	owner common.Address
}

// headerRequestTTL is how long an answer to a header request is accepted
// (AUD5-3A-10 fix round 1). Since X-2 an answer past it is dropped before it
// is decoded, so it must cover the slowest answer an honest peer may deliver:
// an sh frame of MaxMsgSizeSync at the transport's own bound (the sender's
// size-based deadline plus the receiver's slack, tcpip.FrameDeliveryBound:
// 6.5 min for 16 MiB) plus headerRequestTTLMargin for our request's queueing
// and the peer's building of the answer - 7.5 min. It governs ONLY which
// answers are accepted and when a record expires; when the node asks again
// is set by allowHeaderRequest (headerRequestMinInterval /
// headerRequestFetchingInterval), the fork limiter and the stall watchdog,
// none of which reads a pending record, so a lost request is re-asked as
// soon as before.
var headerRequestTTL = tcpip.FrameDeliveryBound(int64(common.MaxMsgSizeSync)) + headerRequestTTLMargin

const (
	// headerRequestTTLMargin: our request's wait in our send queue and the
	// peer's queueing and building of its answer.
	headerRequestTTLMargin = time.Minute
	// maxOutstandingHeaderRequests bounds the per-peer list; the oldest goes.
	maxOutstandingHeaderRequests = 4
	// maxHeaderRequestPeers bounds the peers holding request records (X-2,
	// AUD5-3A-10). Requests go to connected sync peers only, at most
	// MaxInboundConnectionsPerTopic + MaxPeersConnected (70) at a time; a
	// record outlives its peer's connection by at most headerRequestTTL.
	// When a new peer finds the table full, expired records go first, then
	// the stalest peer without a live sync connection, and only then the
	// stalest connected one (whose large answer may still be in flight).
	maxHeaderRequestPeers = 256
)

// syncConnectedPeers is the set of peers holding a sync connection (handles,
// or transport addresses); a variable so a test can choose it. Read outside
// pendingHeaderRequestsMutex: it takes tcpip.PeersMutex.
var syncConnectedPeers = func() map[[4]byte]bool {
	out := map[[4]byte]bool{}
	for k := range tcpip.GetPeersConnected(tcpip.SyncTopic) {
		var a [4]byte
		copy(a[:], k[2:])
		out[a] = true
	}
	return out
}

var (
	pendingHeaderRequestsMutex sync.Mutex
	pendingHeaderRequests      = map[[4]byte][]headerRequest{}
)

// recordHeaderRequest records a routine request to addr's current owner as
// if it had been queued now (tests, and the reference for sendHeaderRequest).
func recordHeaderRequest(addr [4]byte, from, to int64) {
	addHeaderRequest(addr, headerRequest{from: from, to: to, at: time.Now(), owner: tcpip.RefOf(addr).Owner})
}

func recordForkHeaderRequest(addr [4]byte, from, to int64) {
	addHeaderRequest(addr, headerRequest{from: from, to: to, at: time.Now(), fork: true, owner: tcpip.RefOf(addr).Owner})
}

// addHeaderRequest stores r under addr; records of another owner of addr's
// handle are dropped first (they are no longer this key's peer's).
func addHeaderRequest(addr [4]byte, r headerRequest) {
	// Which peers are connected matters only when a new peer meets a full
	// table; read before the lock (order: PeersMutex is never taken under
	// pendingHeaderRequestsMutex).
	var connected map[[4]byte]bool
	pendingHeaderRequestsMutex.Lock()
	_, known := pendingHeaderRequests[addr]
	full := len(pendingHeaderRequests) >= maxHeaderRequestPeers
	pendingHeaderRequestsMutex.Unlock()
	if !known && full {
		connected = syncConnectedPeers()
	}
	pendingHeaderRequestsMutex.Lock()
	defer pendingHeaderRequestsMutex.Unlock()
	if _, ok := pendingHeaderRequests[addr]; !ok && len(pendingHeaderRequests) >= maxHeaderRequestPeers {
		makeRoomForHeaderRequestPeerLocked(r.at, connected)
	}
	reqs := pendingHeaderRequests[addr]
	for _, q := range reqs {
		if !sameOwner(q.owner, r.owner) {
			reqs = nil // all of one key's records share an owner
			break
		}
	}
	reqs = append(reqs, r)
	if len(reqs) > maxOutstandingHeaderRequests {
		reqs = reqs[len(reqs)-maxOutstandingHeaderRequests:]
	}
	pendingHeaderRequests[addr] = reqs
}

// makeRoomForHeaderRequestPeerLocked frees one peer's place in
// pendingHeaderRequests: every peer whose records have all expired, or else
// the stalest peer (newest request the oldest) not in connected, or else the
// stalest of all. The caller holds pendingHeaderRequestsMutex.
func makeRoomForHeaderRequestPeerLocked(now time.Time, connected map[[4]byte]bool) {
	var stalest, stalestIdle [4]byte
	var stalestAt, stalestIdleAt time.Time
	found, foundIdle := false, false
	for a, reqs := range pendingHeaderRequests {
		newest := reqs[0].at
		for _, q := range reqs[1:] {
			if q.at.After(newest) {
				newest = q.at
			}
		}
		if now.Sub(newest) > headerRequestTTL {
			delete(pendingHeaderRequests, a)
			continue
		}
		if !found || newest.Before(stalestAt) {
			stalest, stalestAt, found = a, newest, true
		}
		if !connected[a] && (!foundIdle || newest.Before(stalestIdleAt)) {
			stalestIdle, stalestIdleAt, foundIdle = a, newest, true
		}
	}
	if len(pendingHeaderRequests) < maxHeaderRequestPeers {
		return
	}
	if foundIdle {
		delete(pendingHeaderRequests, stalestIdle)
	} else if found {
		delete(pendingHeaderRequests, stalest)
	}
}

// takeHeaderRequest reports whether a batch spanning [first, last] from addr
// answers a live request, and consumes that request if so. fork reports that
// the request consumed was a fork-resolution one; when both kinds match, the
// fork request is taken, since only it lets a batch below our tip through.
func takeHeaderRequest(addr [4]byte, first, last int64) (matched, fork bool) {
	matched, fork, _, _ = takeHeaderRequestWithEvidence(addr, first, last)
	return matched, fork
}

// headerRequestRank orders the records one answer matches: a fork request
// first (only it lets a batch below our tip through), then a routine request
// made inside a catch-up grace that waits for this peer (graceLive, from
// graceStart on), then any other. Among equal ranks the oldest is taken.
// The rank only chooses AMONG matching records - an answer that matches any
// record is still taken - so nothing is refused that was accepted before.
func headerRequestRank(r headerRequest, graceStart time.Time, graceLive bool) int {
	switch {
	case r.fork:
		return 2
	case graceLive && !r.at.Before(graceStart):
		return 1
	default:
		return 0
	}
}

// takeHeaderRequestWithEvidence is takeHeaderRequest that also returns the
// branch evidence a consumed fork request carries and when the consumed
// request was made (for the catch-up grace, ruling R16). With several
// records matching (requests are re-sent every 1 s / 15 s, often for the
// same range), a fork record goes first, then one made inside a catch-up
// grace waiting for addr, so an honest answer to the grace's own request is
// not matched to an older twin and the grace ends at once.
func takeHeaderRequestWithEvidence(addr [4]byte, first, last int64) (matched, fork bool, ev *branchEvidence, at time.Time) {
	owner := tcpip.RefOf(addr).Owner // before the lock: takes handleMutex
	graceStart, graceLive := common.CatchUpGraceStartFor(addr)
	pendingHeaderRequestsMutex.Lock()
	defer pendingHeaderRequestsMutex.Unlock()
	dropOtherOwnersLocked(addr, owner)
	now := time.Now()
	pick, pickRank := -1, -1
	for i, r := range pendingHeaderRequests[addr] {
		if now.Sub(r.at) > headerRequestTTL || first < r.from || last > r.to {
			continue
		}
		if rank := headerRequestRank(r, graceStart, graceLive); rank > pickRank {
			pick, pickRank = i, rank
		}
	}
	kept := make([]headerRequest, 0, len(pendingHeaderRequests[addr]))
	for i, r := range pendingHeaderRequests[addr] {
		if i == pick {
			matched, fork, ev, at = true, r.fork, r.evidence, r.at
			continue
		}
		if now.Sub(r.at) > headerRequestTTL {
			continue
		}
		kept = append(kept, r)
	}
	if len(kept) == 0 {
		delete(pendingHeaderRequests, addr)
	} else {
		pendingHeaderRequests[addr] = kept
	}
	return matched, fork, ev, at
}

// dropOtherOwnersLocked removes addr's records when they were made for
// another owner of addr's handle than owner, its owner now. The caller holds
// pendingHeaderRequestsMutex.
func dropOtherOwnersLocked(addr [4]byte, owner common.Address) {
	if reqs, ok := pendingHeaderRequests[addr]; ok && len(reqs) > 0 && !sameOwner(reqs[0].owner, owner) {
		delete(pendingHeaderRequests, addr)
	}
}

// takeAnyHeaderRequest consumes one of addr's live routine header requests,
// reporting whether there was one and when it was made: the match for an
// answer that carries no heights (an empty sh), which takeHeaderRequest
// cannot place. As there, a record made inside a catch-up grace waiting for
// addr is preferred, else the oldest. The caller judges the answer by that
// time (common.EndCatchUpGraceAnswering).
func takeAnyHeaderRequest(addr [4]byte) (at time.Time, ok bool) {
	owner := tcpip.RefOf(addr).Owner // before the lock: takes handleMutex
	graceStart, graceLive := common.CatchUpGraceStartFor(addr)
	pendingHeaderRequestsMutex.Lock()
	defer pendingHeaderRequestsMutex.Unlock()
	dropOtherOwnersLocked(addr, owner)
	now := time.Now()
	pick, pickRank := -1, -1
	for i, r := range pendingHeaderRequests[addr] {
		if r.fork || now.Sub(r.at) > headerRequestTTL {
			continue
		}
		if rank := headerRequestRank(r, graceStart, graceLive); rank > pickRank {
			pick, pickRank = i, rank
		}
	}
	if pick < 0 {
		return time.Time{}, false
	}
	at = pendingHeaderRequests[addr][pick].at
	reqs := append(append([]headerRequest{}, pendingHeaderRequests[addr][:pick]...), pendingHeaderRequests[addr][pick+1:]...)
	if len(reqs) == 0 {
		delete(pendingHeaderRequests, addr)
	} else {
		pendingHeaderRequests[addr] = reqs
	}
	return at, true
}

func Send(addr [4]byte, nb []byte) bool {
	nb = append(addr[:], nb...)
	if services.SendMutexSync.TryLock() {
		defer services.SendMutexSync.Unlock()
		select {
		case services.SendChanSync <- nb:
			return true
		default:
			return false
		}
	}
	return false
}

// syncProgress tracks how long the local height has stood still, so a sync that
// is waiting on data that will never arrive can be detected. Only ever touched
// by checkSyncStall, which runs on the single sendSyncMsgInLoop goroutine.
type syncProgress struct {
	height int64
	since  time.Time
	// noClaimRounds counts consecutive stall rounds with a connected sync peer
	// but zero live height claims - the signature of a half-dead sync link.
	noClaimRounds int
}

var progress = syncProgress{height: -1}

// checkSyncStall unsticks a sync that has stopped advancing for
// SyncStallTimeout, WITHOUT giving blocks back.
//
// The sync protocol has no retry of its own: a node that asked a peer for a
// block's transactions ("bt") and never got the answer ("bx") keeps re-checking
// the same incomplete block forever. That used to be solved by rewinding two
// blocks so the peer's next batch would overlap and the request be re-issued.
//
// Rewinding is gone. It treated a lost message by destroying confirmed local
// state, and it could not tell that case apart from the several others that
// look identical from here — a half-dead link, a peer that is simply behind,
// a claim that never arrived. When it guessed wrong it walked the chain
// backwards, and every rewind reopened a window for the accounting and supply
// invariants that the fork-resolution path already handles properly.
//
// What replaced it costs nothing if it guesses wrong: ask the peers directly
// for the next bucket of headers, and tear down a sync link that has gone
// quiet. A peer that is behind ignores the request; an ahead peer answers, and
// the answer both advances the chain and re-runs the missing-transaction
// census that the rewind was trying to trigger by force.

func checkSyncStall(now time.Time) {
	h := common.GetHeight()

	if h != progress.height {
		progress.height = h
		progress.since = now
		return
	}
	if !common.IsSyncing.Load() {
		// Standing still while caught up is the normal state, not a stall.
		progress.since = now
		return
	}
	if progress.since.IsZero() {
		progress.since = now
		return
	}
	if now.Sub(progress.since) < SyncStallTimeout {
		return
	}

	// A held syncProcessMutex means a batch is actively being verified or its
	// missing transactions are being fetched — the very work a stall watchdog
	// exists to restart. During that work the 'hi' stream queues behind the
	// same handler, so claims EXPECTEDLY go stale; acting on that (recycling
	// the sync connection, blind requests) tore down a healthy link mid-batch
	// and turned a slow catch-up into connection churn. Busy is not stalled.
	if !syncProcessMutex.TryLock() {
		progress.since = now
		return
	}
	syncProcessMutex.Unlock()

	// Missing-transaction answers actively arriving are progress even while
	// the height stands still: a full-block backlog of tens of thousands of
	// transactions legitimately takes minutes to stream in at 500 per answer.
	// Acting then only enlarges the missing set, so the fetch never converges.
	if transactionServices.TimeSinceLastBxArrival() < SyncStallTimeout {
		progress.since = now
		return
	}

	// syncPeers counts real peers only, so the log separates "nobody is
	// connected on the sync topic" from "connected, but their 'hi' is not
	// arriving" - the two need different fixes.
	_, live := peersAhead(h)
	syncPeers := tcpip.CountPeersOnTopic(tcpip.SyncTopic)
	logger.GetLogger().Printf("sync stalled at height %d for %s (livePeerClaims=%d syncPeers=%d)",
		h, now.Sub(progress.since).Truncate(time.Second), live, syncPeers)

	// A sync peer that is connected yet delivers no 'hi' for two full stall
	// rounds (and answers no blind header request either) is a half-dead
	// link - typically the peer's send side still points at a stream from
	// before our restart, which no timeout on our side can detect. Tear the
	// sync-topic connection down and re-dial, exactly as the missing-tx
	// path recycles the transaction topic.
	if live == 0 && syncPeers > 0 {
		progress.noClaimRounds++
		if progress.noClaimRounds >= 2 {
			progress.noClaimRounds = 0
			for topicip := range tcpip.GetPeersConnected(tcpip.SyncTopic) {
				var ip [4]byte
				copy(ip[:], topicip[2:])
				if tcpip.IsSelfIP(ip) {
					continue
				}
				// The owner is captured with the snapshot: a handle
				// handed to another node since is left alone.
				ref := tcpip.RefOf(ip)
				logger.GetLogger().Printf("no 'hi' from %s for two stall rounds - recycling the sync-topic connection", tcpip.PeerLabel(ip))
				tcpip.RecycleTopicConnection(tcpip.SyncTopic, ref)
			}
		}
	} else {
		progress.noClaimRounds = 0
	}

	// Deliberately NO state rewind. A stalled-on-data node's state at h is
	// perfectly valid — the peer just needs to resend from h+1, and header
	// requests are anchored at our own height, so the blind request below asks
	// for exactly that. The old 2-block rewind was strictly harmful: account
	// snapshots exist once per 20-block batch, so it landed on the nearest
	// snapshot up to 20 blocks back and forced a whole batch to be
	// re-downloaded per stall round; a genuine fork at our tip is detected by
	// the sh handler's own fork paths when the batch arrives.
	//
	// The request goes to EVERY sync peer, not only the ones known to be
	// ahead: a peer whose 'hi' is not reaching us has no recorded height, and
	// it is exactly the peer most likely to be the one holding up the sync. A
	// peer that is behind simply ignores it.
	if syncPeers > 0 {
		sent := 0
		for topicip := range tcpip.GetPeersConnected(tcpip.SyncTopic) {
			var ip [4]byte
			copy(ip[:], topicip[2:])
			if tcpip.IsSelfIP(ip) {
				continue
			}
			if SendGetHeaders(ip, h+common.NumberOfHashesInBucket) {
				sent++
			}
		}
		logger.GetLogger().Printf("sync stall recovery: blind header request up to height %d queued for %d sync peer(s)",
			h+common.NumberOfHashesInBucket, sent)
	} else {
		logger.GetLogger().Println("sync stall recovery: no sync peer is connected, so no batch can be requested")
	}

	// Pace this by SyncStallTimeout rather than repeating it every second.
	progress.height = common.GetHeight()
	progress.since = now
}

// settleKeptSuffix drops or re-applies the blocks a fork rewind kept
// (services.RestoreKeptSuffixIfDue, audit 2026-12-04 H2). It runs with no peer
// connected too: a branch whose peers vanished is exactly the one to give up.
// syncProcessMutex keeps it out of an in-flight batch.
func settleKeptSuffix(now time.Time) {
	if !services.HasKeptSuffix() {
		return
	}
	syncProcessMutex.Lock()
	defer syncProcessMutex.Unlock()
	services.RestoreKeptSuffixIfDue(now)
}

// syncModeFromEvidence: IsSyncing was set because of verified headers ahead
// or the catch-up grace after them (audit 2026-12-05 NETWORK-01), so
// releaseLapsedSyncMode may clear it once that evidence lapses.
var syncModeFromEvidence atomic.Bool

// releaseLapsedSyncMode clears IsSyncing set by verified headers once they
// lapsed - VerifiedAheadTTL without progress on them, or the catch-up grace
// expired unanswered - and nothing else keeps the node behind. Without it the
// flag stayed set until some peer's 'hi' at our height happened to clear it.
// syncProcessMutex keeps it out of an in-flight batch. Run by the sync loop.
func releaseLapsedSyncMode() {
	if !syncModeFromEvidence.Load() {
		return
	}
	if !common.IsSyncing.Load() {
		syncModeFromEvidence.Store(false) // cleared elsewhere meanwhile
		return
	}
	if common.VerifiedAhead() > 0 || common.IsBehindNetwork() || !syncProcessMutex.TryLock() {
		return
	}
	defer syncProcessMutex.Unlock()
	if common.VerifiedAhead() > 0 || common.IsBehindNetwork() {
		return
	}
	logger.GetLogger().Println("verified headers ahead lapsed without progress - leaving sync mode")
	syncModeFromEvidence.Store(false)
	common.IsSyncing.Store(false)
}

func sendSyncMsgInLoop() {
	for {
		settleKeptSuffix(time.Now())
		releaseLapsedSyncMode()
		sweepBodiesPeriodically(time.Now())
		if len(tcpip.GetPeersConnected(tcpip.SyncTopic)) == 0 {
			time.Sleep(3 * time.Second)
			continue
		}
		checkSyncStall(time.Now())
		n := generateSyncMsgHeight()
		if !Send([4]byte{0, 0, 0, 0}, n) {
			logger.GetLogger().Println("could not send 'hi' message")
		}
		time.Sleep(time.Second)
	}
}

// sweepBodiesPeriodically deletes released D0 bodies whose window has
// passed at most once per transactionsPool.PeriodicSweepInterval, under
// common.BlockMutex and never inside an open block batch, so they leave
// even while no block applies (stage 2C task 9, fix round 1).
func sweepBodiesPeriodically(now time.Time) {
	transactionsPool.PeriodicSweep(now)
}

func startPublishingSyncMsg() {

	tcpip.RegisterTopicHandler(tcpip.SyncTopic, OnMessage)
	go tcpip.StartNewListener(tcpip.SyncTopic)
	go tcpip.LoopSend(services.SendChanSync, tcpip.SyncTopic)
}

func StartSubscribingSyncMsg(ip [4]byte) {

	recvChan := make(chan []byte, 100) // Use a buffered channel
	quit := false
	var ipr [4]byte
	go tcpip.StartNewConnection(ip, recvChan, tcpip.SyncTopic)
	for !services.QUIT.Load() && !quit {
		select {
		case s := <-recvChan:
			if len(s) == 4 && bytes.Equal(s, []byte("EXIT")) {
				quit = true
				break
			}
			if len(s) > 4 {
				copy(ipr[:], s[:4])
				OnMessage(ipr, s[4:])
			}
		case <-tcpip.Quit:
			services.QUIT.Store(true)
		}
	}
}
