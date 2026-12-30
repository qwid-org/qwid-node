package syncServices

import (
	"bytes"
	"errors"
	"fmt"
	"runtime/debug"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qwid-org/qwid-node/logger"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/message"
	"github.com/qwid-org/qwid-node/services"
	nonceServices "github.com/qwid-org/qwid-node/services/nonceService"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

var err error

// clampHeaderSpan bounds [bHeight, eHeight] so eHeight-bHeight <= NumberOfHashesInBucket
// and bHeight <= eHeight, matching the legitimate sync batch size, so a malicious peer
// cannot request an enormous header range. NP-M13.
func clampHeaderSpan(bHeight, eHeight int64) (int64, int64) {
	if eHeight < bHeight {
		eHeight = bHeight
	}
	if eHeight-bHeight > common.NumberOfHashesInBucket {
		eHeight = bHeight + common.NumberOfHashesInBucket
	}
	return bHeight, eHeight
}

// batchIndicesConsecutive reports whether the heights of a header batch form
// one ascending run without gaps or repeats, as an honest peer sends them.
func batchIndicesConsecutive(indices []int64) bool {
	if len(indices) == 0 {
		return false
	}
	for i := 1; i < len(indices); i++ {
		if indices[i] != indices[i-1]+1 {
			return false
		}
	}
	return true
}

var (
	// connectingPeers holds the discovery dials in flight, keyed by topic
	// and address, each with the transport IP of the peer whose 'hi'
	// advertised it. A dial keeps its entry until its connection ends.
	connectingPeers      = make(map[[6]byte][4]byte)
	connectingPeersMutex sync.Mutex
	syncProcessMutex     sync.Mutex
)

// maxPendingDials is the global budget of discovery dials in flight (NP-H12).
func maxPendingDials() int { return 3 * common.MaxPeersConnected }

// maxDialsPerAdvertiser is the part of that budget the 'hi' messages of one
// advertiser hold together (NP-H12, LEDGER-09): what one 'hi' can start, its
// MaxPeersSharedInHi addresses on the three topics. Without it one peer
// listing new unreachable addresses in each 'hi' took every slot and stalled
// discovery for every other peer.
func maxDialsPerAdvertiser() int { return 3 * common.MaxPeersSharedInHi }

// dialPending reports whether a discovery dial for key is in flight. The
// caller holds connectingPeersMutex.
func dialPending(key [6]byte) bool {
	_, ok := connectingPeers[key]
	return ok
}

// reserveDialSlot reports whether another discovery dial advertised by
// advertiser (a transport IP) may start: within the budget and within the
// advertiser's share. The caller holds connectingPeersMutex and adds the
// dial's key right after a true answer; a dial over either is skipped
// (discovery repeats in every 'hi'), never queued. The slot is freed when the
// dial's goroutine deletes its key.
func reserveDialSlot(advertiser [4]byte) bool {
	if len(connectingPeers) >= maxPendingDials() {
		return false
	}
	n := 0
	for _, a := range connectingPeers {
		if a == advertiser {
			n++
		}
	}
	return n < maxDialsPerAdvertiser()
}

// peerHeightClaim tracks a peer's claimed height with timestamp
type peerHeightClaim struct {
	height    int64
	blockHash []byte
	timestamp time.Time
}

// syncPeerCount reports how many real peers are connected on the sync topic.
// A function variable so tests can pin the peer count.
var syncPeerCount = func() int { return tcpip.CountPeersOnTopic(tcpip.SyncTopic) }

var (
	peerHeightClaims      = make(map[[4]byte]peerHeightClaim)
	peerHeightClaimsMutex sync.RWMutex
	// MaxHeightJumpWithoutConsensus - if a peer claims height more than this ahead,
	// require multiple peers to confirm before syncing
	MaxHeightJumpWithoutConsensus int64 = 4
	// ClaimExpiryDuration - how long before a height claim expires. Must
	// comfortably outlive one sync batch (observed ~70s for 20 full blocks):
	// while the batch handler runs, incoming 'hi' queue behind it unprocessed,
	// and with a shorter expiry every claim died mid-batch — the stall watchdog
	// then saw "no live peer" and recycled a healthy connection. Claims refresh
	// about every second in normal operation, so the only cost of a longer
	// expiry is how late a DEAD peer's claim stops counting; the quiet-death
	// watchdog reacts to a dead peer well before that matters.
	ClaimExpiryDuration = 90 * time.Second
	// SyncStallTimeout - how long the local height may stay put while syncing
	// before the sync is treated as stalled. A dropped connection can lose either
	// our "bt" request for a block's transactions or the peer's "bx" answer, and
	// nothing in the protocol retries on its own, so the node would wait forever.
	SyncStallTimeout = 45 * time.Second
)

// recordPeerHeightClaim stores a peer's height claim.
//
// Our own address is never recorded. A node keeps a sync connection to itself
// (the genesis/self-nonce path dials our own listener), so our own 'hi' comes
// straight back to us. Stored as a claim it becomes a phantom peer that always
// sits at exactly our height - and after the stall watchdog rewinds a couple of
// blocks, ABOVE it. The node then asks itself for the batch, answers itself with
// blocks it already has ("shorter other chain"), never advances, rewinds again,
// and walks the chain backwards two blocks per timeout forever.
func recordPeerHeightClaim(addr [4]byte, height int64, blockHash []byte) {
	if tcpip.IsSelfIP(addr) {
		return
	}
	peerHeightClaimsMutex.Lock()
	defer peerHeightClaimsMutex.Unlock()
	// A copy: blockHash is a slice of the received message, and the claim
	// lives 90 s - it kept a whole frame of up to 16 MiB alive (review
	// 2026-12-19 M2).
	peerHeightClaims[addr] = peerHeightClaim{
		height:    height,
		blockHash: append([]byte(nil), blockHash[:min(len(blockHash), common.HashLength)]...),
		timestamp: time.Now(),
	}
}

// peerGenesisAccepted reports whether a 'hi' came from a node on our chain.
//
// ChainID, checked one layer down in message.BaseMessage, only establishes that
// the sender uses the same numeric chain ID. Two networks started from
// different genesis configs - a testnet reset, different operator keys, a
// different staked allocation - can share that number and are otherwise
// indistinguishable to the sync service.
//
// A peer that sends no GB tag is rejected too: it is running a version from
// before this check, and accepting it would leave the hole open to anyone who
// simply omits the tag.
func peerGenesisAccepted(txn map[[2]byte][][]byte) (bool, string) {
	gb := txn[[2]byte{'G', 'B'}]
	if len(gb) == 0 {
		return false, "sent no genesis hash (node predates the genesis handshake)"
	}
	if !bytes.Equal(gb[0], localGenesisHash) {
		return false, fmt.Sprintf("genesis %x, ours is %x", gb[0], localGenesisHash)
	}
	return true, ""
}

// firstItemOfLen returns the first value stored under key when the topic is
// present, has at least one item, and that item is at least minLen bytes. It
// guards the map-index → [0] → fixed-width-decode chain that a malformed peer
// message would otherwise panic on (QWID-2026-17): an absent topic yields a nil
// slice, an empty item list makes [0] panic, and GetInt64FromByte panics on a
// slice shorter than 8 bytes.
func firstItemOfLen(txn map[[2]byte][][]byte, key [2]byte, minLen int) ([]byte, bool) {
	v, ok := txn[key]
	if !ok || len(v) == 0 || len(v[0]) < minLen {
		return nil, false
	}
	return v[0], true
}

var (
	genesisRejectionLogTimes      = make(map[[4]byte]time.Time)
	genesisRejectionLogTimesMutex sync.Mutex
	// genesisRejectionLogInterval bounds how often a genesis-mismatch rejection
	// from the same address is logged. 'hi' is broadcast roughly every second
	// per peer (sendSyncMsgInLoop), and DropTopicConnection does not stop the
	// peer from reconnecting, so a misconfigured or foreign peer's reconnect
	// cadence is on the order of ten seconds - logging every rejection turns
	// one bad peer into an endless two-line-per-cycle churn. Ten minutes is far
	// longer than that cadence (so it actually suppresses the churn) while
	// still surfacing a persistent misconfiguration well within an hour of
	// someone tailing the log.
	genesisRejectionLogInterval = 10 * time.Minute
)

// shouldLogRejection reports whether a genesis-mismatch rejection from addr is
// worth logging now, and if so records that it was, so the next call for the
// same address within genesisRejectionLogInterval returns false. It also
// prunes entries older than the interval - the same "walk and delete expired"
// approach cleanupExpiredClaims uses for peerHeightClaims - so a flood of
// rejections from forged source addresses cannot grow this map without bound.
func shouldLogRejection(addr [4]byte) bool {
	now := time.Now()
	genesisRejectionLogTimesMutex.Lock()
	defer genesisRejectionLogTimesMutex.Unlock()
	for a, t := range genesisRejectionLogTimes {
		if now.Sub(t) > genesisRejectionLogInterval {
			delete(genesisRejectionLogTimes, a)
		}
	}
	if last, ok := genesisRejectionLogTimes[addr]; ok && now.Sub(last) < genesisRejectionLogInterval {
		return false
	}
	genesisRejectionLogTimes[addr] = now
	return true
}

// liveClaimsBySource returns the highest live height claimed by each claim
// SOURCE - the transport IP behind a peer handle. Callers hold
// peerHeightClaimsMutex.
//
// S2-03: a handle is minted per handshake key, and keys cost nothing to
// generate, so counting handles let one machine with two keys "corroborate"
// any height (it then stopped block production; since NETWORK-01 no claim
// does). Witnesses are counted per source: the sync target and the large-sync
// quorum use them.
func liveClaimsBySource(now time.Time) map[[4]byte]int64 {
	out := map[[4]byte]int64{}
	for addr, claim := range peerHeightClaims {
		if now.Sub(claim.timestamp) > ClaimExpiryDuration || tcpip.IsSelfIP(addr) {
			continue
		}
		src := addr
		if real, ok := tcpip.RealIPForHandle(addr); ok {
			src = real
		}
		if h, seen := out[src]; !seen || claim.height > h {
			out[src] = claim.height
		}
	}
	return out
}

// topTwo returns the highest and second-highest values and how many there are.
func topTwo(heights map[[4]byte]int64) (best, second int64, n int) {
	for _, h := range heights {
		n++
		if h > best {
			second, best = best, h
		} else if h > second {
			second = h
		}
	}
	return best, second, n
}

// shouldSyncToHeight determines if we should sync based on peer claims
// Returns true if sync should proceed, and the validated target height
func shouldSyncToHeight(claimedHeight int64, localHeight int64) (bool, int64) {
	peerHeightClaimsMutex.RLock()
	defer peerHeightClaimsMutex.RUnlock()

	heightDiff := claimedHeight - localHeight
	if heightDiff <= 0 {
		return false, localHeight
	}

	// For small height differences, trust single peer
	if heightDiff <= MaxHeightJumpWithoutConsensus {
		return true, claimedHeight
	}

	// HEIGHT_OF_NETWORK is the operator's own statement of how high the network
	// is, so a claim within it needs no multi-peer confirmation - the operator
	// already confirmed it. Without this, a node with a single peer crawls one
	// bucket per round toward a height its operator knows to be real, logging
	// "not confirmed by enough peers" the whole way. This only lifts the rate
	// limit: every block is still verified before it is applied (header,
	// state root, every transaction signature), and a rewind happens only to
	// the ancestor of a verified competing block (S2-01) - a lying peer can
	// waste our time, not feed us an invalid chain.
	if claimedHeight <= common.CurrentHeightOfNetwork {
		return true, claimedHeight
	}

	// For large height differences, require multiple peers to agree — the base
	// quorum comes from common.MinPeersForLargeSync (operator-tunable via
	// MIN_PEERS_FOR_LARGE_SYNC in ~/.qwid/.env, default 3) — but never more
	// peers than are actually connected on the sync topic. On a small network
	// (two nodes: exactly one peer) a fixed quorum can never be met, so a
	// lagging node crawled one bucket per round toward a height its only peer
	// kept honestly reporting, and any hiccup in 'hi' delivery turned the crawl
	// into a full stall. Blocks are verified before they are applied and
	// rewinds need a verified competing block regardless (S2-01, S2-11); this
	// quorum only rate-limits how fast we ask.
	required := common.MinPeersForLargeSync
	if peers := syncPeerCount(); peers < required {
		required = peers
	}
	if required < 1 {
		required = 1
	}

	peersAtOrAboveHeight := 0
	maxConfirmedHeight := localHeight

	// Expired claims and our own echoed-back height are already left out:
	// confirming a large sync with ourselves is no confirmation at all.
	for _, height := range liveClaimsBySource(time.Now()) {
		if height >= claimedHeight {
			peersAtOrAboveHeight++
		}
		if height > maxConfirmedHeight {
			maxConfirmedHeight = height
		}
	}

	if peersAtOrAboveHeight >= required {
		if required < common.MinPeersForLargeSync {
			logger.GetLogger().Printf("Large sync approved: %d/%d connected sync peer(s) confirm height >= %d", peersAtOrAboveHeight, required, claimedHeight)
		} else {
			logger.GetLogger().Printf("Large sync approved: %d peers confirm height >= %d", peersAtOrAboveHeight, claimedHeight)
		}
		return true, claimedHeight
	}

	// Not enough peers confirm - only sync up to a safe limit. One batch worth of
	// blocks (NumberOfHashesInBucket, the span clampHeaderSpan already allows) so
	// a node that is tens of thousands of blocks behind a single peer still
	// catches up in reasonable time. This only rate-limits: every block is fully
	// verified regardless, so a larger step grants a malicious peer nothing.
	safeHeight := localHeight + common.NumberOfHashesInBucket
	if safeHeight < claimedHeight {
		logger.GetLogger().Printf("Large height claim %d not confirmed by enough peers (%d/%d), limiting to %d",
			claimedHeight, peersAtOrAboveHeight, required, safeHeight)
		return true, safeHeight
	}

	return true, claimedHeight
}

// networkHeight derives the height the network is at from the live peer height
// claims. With a single live peer we take its claim; with two or more we take
// the second highest, so one lying peer can neither drive our sync target to an
// impossible height nor pull it down by claiming a low one. Block production
// does not depend on it (common.IsBehindNetwork, NETWORK-01). With no live
// claims we fall back to the HEIGHT_OF_NETWORK hint.
func networkHeight() int64 {
	if h, ok := peerNetworkHeight(); ok {
		return h
	}
	return common.CurrentHeightOfNetwork
}

// peerNetworkHeight is networkHeight from live peer claims alone: ok=false
// when no claim is live, instead of falling back to the HEIGHT_OF_NETWORK
// setting - an operator's figure, not something a peer reported.
func peerNetworkHeight() (int64, bool) {
	peerHeightClaimsMutex.RLock()
	defer peerHeightClaimsMutex.RUnlock()

	best, second, live := topTwo(liveClaimsBySource(time.Now()))
	switch {
	case live == 0:
		return 0, false
	case live == 1:
		return best, true
	default:
		return second, true
	}
}

// peerTarget is one live peer claim we may request a batch from.
type peerTarget struct {
	addr   [4]byte
	height int64
}

// peersAhead returns the live claims above height, and how many live claims
// there are in total. Self addresses are skipped here as well as at record time,
// so a claim that predates that guard can never make us request a batch from
// ourselves.
func peersAhead(height int64) (targets []peerTarget, live int) {
	peerHeightClaimsMutex.RLock()
	defer peerHeightClaimsMutex.RUnlock()

	now := time.Now()
	for addr, claim := range peerHeightClaims {
		if now.Sub(claim.timestamp) > ClaimExpiryDuration || tcpip.IsSelfIP(addr) {
			continue
		}
		live++
		if claim.height > height {
			targets = append(targets, peerTarget{addr: addr, height: claim.height})
		}
	}
	return targets, live
}

// otherSyncPeer is a sync peer to ask again for a transaction body whose
// provisional copy failed its signature (AUD5-3A-7, ruling R17): a live
// claim (ClaimExpiryDuration) above height - our tip: a peer ahead of us,
// as escalation asks (peersAhead) - from a source not in exclude (the batch's server and the bodies'
// suppliers). Claims cost nothing to make, so the highest is NOT preferred
// (an attacker claiming the highest height would be asked on every round):
// the candidates, in address order, are taken in turn (reRequestRotation).
// false when there is none.
func otherSyncPeer(height int64, exclude map[[4]byte]bool) ([4]byte, bool) {
	peerHeightClaimsMutex.RLock()
	now := time.Now()
	var candidates [][4]byte
	for addr, claim := range peerHeightClaims {
		if exclude[addr] || claim.height <= height || now.Sub(claim.timestamp) > ClaimExpiryDuration || tcpip.IsSelfIP(addr) {
			continue
		}
		candidates = append(candidates, addr)
	}
	peerHeightClaimsMutex.RUnlock()
	if len(candidates) == 0 {
		return [4]byte{}, false
	}
	sort.Slice(candidates, func(i, j int) bool { return bytes.Compare(candidates[i][:], candidates[j][:]) < 0 })
	n := atomic.AddUint64(&reRequestRotation, 1) - 1
	return candidates[n%uint64(len(candidates))], true
}

// reRequestRotation turns otherSyncPeer's choice over the candidates.
var reRequestRotation uint64

// requestHeadersFromPeersAhead asks every peer whose live claim is above height
// for the next batch, and reports how many requests went out and how many live
// claims exist.
//
// Rewinding on its own does not restart a stalled sync. A batch is requested in
// exactly one place — when WE receive a peer's 'hi' and see it is ahead of us
// (the "hi" case below). Our own 'hi' only announces our height; it asks for
// nothing. So if a peer's 'hi' stops reaching us, the node can rewind forever
// with nothing to import. This is the active push that does not wait for one.
func requestHeadersFromPeersAhead(height int64) (sent int, live int) {
	targets, live := peersAhead(height)

	// shouldSyncToHeight takes the same lock, so it is called only after release.
	for _, t := range targets {
		ok, validated := shouldSyncToHeight(t.height, height)
		if !ok {
			continue
		}
		SendGetHeaders(t.addr, validated)
		sent++
	}
	return sent, live
}

// withoutHashes is hashes without those in drop.
func withoutHashes(hashes, drop [][]byte) [][]byte {
	if len(drop) == 0 {
		return hashes
	}
	skip := make(map[string]struct{}, len(drop))
	for _, d := range drop {
		skip[string(d)] = struct{}{}
	}
	out := hashes[:0:0]
	for _, h := range hashes {
		if _, ok := skip[string(h)]; !ok {
			out = append(out, h)
		}
	}
	return out
}

// applyBlockFunds applies a verified sync block's transfers and state; a
// variable so tests can drive whole batches through the handler with fixture
// blocks that carry no state commitment.
var applyBlockFunds = blocks.CheckBlockAndTransferFunds

// penalizeBatchSource charges the sender of a sync batch for a fault of the
// batch itself (a header whose transaction list CheckBaseBlock refuses).
var penalizeBatchSource = tcpip.ReduceAndCheckIfBanIP

// shHeadersDecoded counts the sh header items decoded (X-2): a test reads
// it to see that an unsolicited batch is dropped before any decode.
var shHeadersDecoded atomic.Uint64

// penalizePeer charges a sync peer for a fault of its own message; a
// variable so a test can count the charges.
var penalizePeer = tcpip.ReduceAndCheckIfBanIP

// syncLocalFaultLogInterval bounds the sync handler's local-fault line to one
// a minute.
const syncLocalFaultLogInterval = time.Minute

// lastSyncLocalFaultLog is when that line was last logged (unix nanoseconds).
var lastSyncLocalFaultLog atomic.Int64

// noteSyncLocalFault logs, at most once a minute, that a batch (or a header,
// or a competing block) was left unjudged because this node could not read
// its own storage (blocks.ErrLocalStorage, AUD5-3A-3).
func noteSyncLocalFault(err error) {
	now := time.Now().UnixNano()
	last := lastSyncLocalFaultLog.Load()
	if now-last < int64(syncLocalFaultLogInterval) || !lastSyncLocalFaultLog.CompareAndSwap(last, now) {
		return
	}
	logger.GetLogger().Println("LOCAL STORAGE FAULT in sync - left unjudged, nobody charged:", err)
}

// batchProducerOK runs with BlockMutex held, against the actual parent of
// the first block we would apply. Fork discovery uses its own archived state.
func batchProducerOK(addr [4]byte, batch []blocks.Block, indices []int64, h int64) bool {
	if common.GetHeight() != h {
		return false
	}
	for i, index := range indices {
		if index != h+1 {
			continue
		}
		parent, err := blocks.LoadBlock(h)
		if err != nil || batch[i].GetHeader().PreviousHash != parent.BlockHash {
			return false
		}
		return judgeBatchBlock(addr, batch[i], parent)
	}
	return false
}

// judgeBatchBlock judges b's producer with blocks.LiveProducerRefusal on the
// live state, which must be the state after parent - b's parent, our tip -
// so the verdict is application's own (ruling R5): a block refused here is
// one CheckBlockAndTransferFunds refuses on the same state, never the
// reverse. In the sync batch the attestations were authenticated by the
// verify pass on the registry from before the batch; LiveProducerRefusal only
// settles them, and application authenticates them again before it settles
// on the same view, so this still refuses nothing application accepts.
// Charged (addr): a bad header signature always (ruling R16), another
// refusal only when b declares our state root (ruling R15); a local fault
// refuses and charges nobody. Runs with BlockMutex held. A variable so tests
// whose fixture blocks are not real can stub it.
var judgeBatchBlock = func(addr [4]byte, b, parent blocks.Block) bool {
	var refusal, rootErr error
	fault := blocks.GuardLocalFault(func() {
		refusal = blocks.LiveProducerRefusal(&b, parent)
		if refusal != nil && !errors.Is(refusal, blocks.ErrLiveHeaderSignature) && !errors.Is(refusal, blocks.ErrLocalStorage) {
			rootErr = blocks.CheckParentStateRoot(b)
		}
	})
	if fault != nil {
		noteSyncLocalFault(fault)
		return false
	}
	if errors.Is(refusal, blocks.ErrLocalStorage) {
		noteSyncLocalFault(refusal)
		return false
	}
	if rootErr != nil && !errors.Is(rootErr, blocks.ErrStateRootMismatch) {
		noteSyncLocalFault(rootErr)
	}
	if refusal != nil {
		logger.GetLogger().Printf("sync block %d refused before application: %v", b.GetHeader().Height, refusal)
	}
	if refusal != nil && rootErr == nil {
		penalizePeer(addr)
	}
	return refusal == nil
}

// The body scans of the sh batch loop: the full list of what a header to be
// fetched lacks, and whether a header that is not fetched lacks any
// (R2-NETWORK-04: a refused header stops at the first missing body).
// Variables so a test can count them.
var (
	missingBodies  = blocks.IsAllTransactions
	anyBodyMissing = blocks.AnyTransactionMissing
)

// checkBatchBlock is the base check of the verify pass; a variable so a test
// can count the blocks it judges.
var checkBatchBlock = func(b, parent blocks.Block, times blocks.TimeSource) (*transactionsPool.MerkleTree, error) {
	return blocks.CheckBaseBlockWith(b, parent, false, times)
}

// fallbackProducer gates a fallback slot (R2-NETWORK-04): the h+1 header's
// producer must be one application admits on our live tip state, its parent
// state - blocks.ProducerEligibleIn on account.LiveView(h+1), the operator,
// node-minimum, top-128 and maturity rules of LiveProducerRefusal (the header
// signature is authenticBatchHeader's). Lottery, timestamp and difficulty
// stay out: they are what the fallback exists for. It decides what this node
// fetches, never what is valid. A refusal charges nobody; a local fault
// refuses. id is the header's delegated account, the payer of its bodies.
//
// The sh handler also asks it about a header above h+1 outside the verified
// run, which it would otherwise verify in full. There our tip is not the
// parent: an account that becomes eligible in a block between is refused, and
// the batch is cut there until that block is applied.
func fallbackProducer(addr [4]byte, b blocks.Block, h int64) (id int, ok bool) {
	common.BlockMutex.Lock()
	defer common.BlockMutex.Unlock()
	if common.GetHeight() != h {
		return 0, false
	}
	var refusal error
	if fault := blocks.GuardLocalFault(func() {
		refusal = blocks.ProducerEligibleIn(account.LiveView(b.GetHeader().Height), b)
	}); fault != nil {
		noteSyncLocalFault(fault)
		return 0, false
	}
	if refusal != nil {
		if logIneligibleFallback(addr) {
			logger.GetLogger().Printf("header %d from %s: producer not eligible on our tip %d (%v) - not fetching its bodies, not verifying it",
				b.GetHeader().Height, tcpip.PeerLabel(addr), h, refusal)
		}
		return 0, false
	}
	return producerAccount(b), true
}

// runListing is a run header's missing bodies and the delegated account they
// are charged to when bx stores them (NETWORK-02). head: the header is the
// one right above our tip (block, on our tip's hash tip).
type runListing struct {
	payer  int
	hashes [][]byte
	head   bool
	block  blocks.Block
	tip    common.Hash
}

// runRoomShort reports whether the run's bytes have room for at most one
// more maximal block (transactionsPool.RunRoomShort). A variable for tests.
var runRoomShort = func(floor bool) bool { return transactionsPool.PoolsTx.RunRoomShort(floor) }

// runHeadToSlot moves the run header right above our tip (l, at h+1) to its
// server's fallback slot when the run cannot take its bodies - the
// expectation set took fewer than it misses, the run's bytes are short,
// or the header's own producer has no room for one more maximal block
// (its bytes or a provisional mark). The slot charges them to the fallback
// tally of the header's producer, one header per source, as for a header
// outside the run; without it such runs could hold our height for as long
// as they are served. False when the producer is not eligible on our tip
// or the slot refuses the header. The caller leaves the header on the run
// when this returns false or the producer's fallback allowance cannot take
// one maximal block, so the header above our tip is still asked for.
func runHeadToSlot(addr [4]byte, l runListing, h int64) bool {
	payer, ok := fallbackProducer(addr, l.block, h)
	if !ok {
		return false
	}
	if transactionServices.RegisterFallbackBodies(addr, l.block.BlockHash, transactionServices.FallbackTip{Height: h, Hash: l.tip}, payer, l.block.TransactionsHashes) != transactionServices.FallbackTaken {
		return false
	}
	logger.GetLogger().Printf("header %d from %s: no run room for its %d missing transaction(s) - fetching them through the fallback slot",
		h+1, tcpip.PeerLabel(addr), len(l.hashes))
	return true
}

// producerAccount is the delegated account b was produced for, -1 when its
// header names none.
func producerAccount(b blocks.Block) int {
	id, _ := account.IntDelegatedAccountFromAddress(b.GetHeader().DelegatedAccount)
	return id
}

// ineligibleFallbackLog bounds fallbackProducer's refusal line to one per
// source per minute; entries older than that leave at the next call.
var ineligibleFallbackLog = struct {
	sync.Mutex
	at map[[4]byte]time.Time
}{at: map[[4]byte]time.Time{}}

func logIneligibleFallback(addr [4]byte) bool {
	now := time.Now()
	ineligibleFallbackLog.Lock()
	defer ineligibleFallbackLog.Unlock()
	for a, t := range ineligibleFallbackLog.at {
		if now.Sub(t) >= time.Minute {
			delete(ineligibleFallbackLog.at, a)
		}
	}
	if _, logged := ineligibleFallbackLog.at[addr]; logged {
		return false
	}
	ineligibleFallbackLog.at[addr] = now
	return true
}

// slowBlockThreshold is the per-block wall time above which the sync apply loop
// logs the block individually, so a pathological block is visible by height.
const slowBlockThreshold = 250 * time.Millisecond

// batchTiming accumulates per-phase durations across one "sh" batch. Sync speed
// complaints are unanswerable from the regular logs - this prints one line per
// batch naming where the time went.
type batchTiming struct {
	start      time.Time
	verify     time.Duration // CheckBaseBlock across the verify pass
	funds      time.Duration // CheckBlockAndTransferFunds (tx sigs, EVM, transfers)
	storeBlock time.Duration // block persistence, per block
	accounts   time.Duration // accounts snapshot, once per batch
	staking    time.Duration // staking snapshots (256 buckets), once per batch
	evm        time.Duration // EVM snapshot (store-on-change), once per batch
	applied    int
	failed     bool // a block of the batch failed to apply or to store
	lastBlock  blocks.Block
	lastParent blocks.Block
}

// applyBlock applies one block of the batch (apply) and stores it (store).
// A failure of either marks the batch failed: the block may have left its
// state half applied (audit 2026-12-05 EVM-05: a panic recovered into an
// error), and the caller's failure path resets it. On success the block is
// the batch's last applied one, read after apply (which may set its fee).
func (t *batchTiming) applyBlock(block *blocks.Block, parent blocks.Block, apply, store func() error) (applyErr, storeErr error) {
	if applyErr = apply(); applyErr != nil {
		t.failed = true
		return applyErr, nil
	}
	if storeErr = store(); storeErr != nil {
		t.failed = true
		return nil, storeErr
	}
	t.applied++
	t.lastBlock, t.lastParent = *block, parent
	return nil, nil
}

// storeSnapshot says whether the batch stores its state snapshots at its end,
// at height: only when it applied blocks, none failed, and height is the last
// applied block's. Nothing is stored after a failed block, even when its
// reset could not move the height.
func (t *batchTiming) storeSnapshot(height int64) bool {
	return t.applied > 0 && !t.failed && height == t.lastBlock.GetHeader().Height
}

func (t *batchTiming) summary() string {
	ms := func(d time.Duration) time.Duration { return d.Truncate(time.Millisecond) }
	return fmt.Sprintf("applied %d blocks in %s (verify=%s funds=%s storeBlock=%s accounts=%s staking=%s evm=%s)",
		t.applied, ms(time.Since(t.start)), ms(t.verify), ms(t.funds), ms(t.storeBlock),
		ms(t.accounts), ms(t.staking), ms(t.evm))
}

// nextBatchTarget decides whether the peer that just served us a batch should
// immediately be asked for the next one, and up to what height. It requires a
// live, still-ahead claim from that peer and runs the claim through the same
// shouldSyncToHeight validation as the 'hi' path.
func nextBatchTarget(addr [4]byte, height int64) (int64, bool) {
	peerHeightClaimsMutex.RLock()
	claim, ok := peerHeightClaims[addr]
	peerHeightClaimsMutex.RUnlock()
	if !ok || time.Since(claim.timestamp) > ClaimExpiryDuration || claim.height <= height {
		return 0, false
	}
	// shouldSyncToHeight takes peerHeightClaimsMutex itself - called unlocked.
	ok, validated := shouldSyncToHeight(claim.height, height)
	if !ok || validated <= height {
		return 0, false
	}
	return validated, true
}

// updateSyncTarget refreshes the network height the node syncs toward (trusts
// a single peer, so a two-node network can catch up). Claims feed nothing that
// gates block production (audit 2026-12-05 NETWORK-01): that is
// common.IsBehindNetwork, from verified headers and HEIGHT_OF_NETWORK only.
func updateSyncTarget() {
	nh := networkHeight()
	common.SetSyncTarget(nh)
	// HeightMax answers "how high is the network" for the stats/UI and for the
	// rewind-step heuristic. Feed it the consensus-filtered peer height, not the
	// throttled per-round sync target: the latter is only ever a batch ahead of
	// us, which made a node 100k blocks behind look all but synced.
	//
	// The CURRENT view, not a running maximum: claims expire after
	// ClaimExpiryDuration, and a maximum kept one wrong claim (a forked or
	// misconfigured peer) on display until the node restarted. Peers' height
	// only - never our own height, nor the HEIGHT_OF_NETWORK setting.
	if ph, ok := peerNetworkHeight(); ok {
		common.SetHeightMax(ph)
	}
}

// cleanupExpiredClaims removes old height claims
func cleanupExpiredClaims() {
	peerHeightClaimsMutex.Lock()
	defer peerHeightClaimsMutex.Unlock()
	now := time.Now()
	for addr, claim := range peerHeightClaims {
		if now.Sub(claim.timestamp) > ClaimExpiryDuration {
			delete(peerHeightClaims, addr)
		}
	}
}

func OnMessage(addr [4]byte, m []byte) {

	h := common.GetHeight()
	// The sender's key with the node id it belongs to now (stage 3B, design
	// section 5 item 4): a drop, a recycle or a fallback request this message
	// leads to acts only while the handle is still that node's, never on a
	// node the handle was handed to meanwhile.
	ref := tcpip.RefOf(addr)

	//logger.GetLogger().Println("New message nonce from:", addr)
	//common.BlockMutex.Lock()
	//defer common.BlockMutex.Unlock()
	defer func() {
		if r := recover(); r != nil {
			debug.PrintStack()
			logger.GetLogger().Println("recover (sync Msg)", r)
		}

	}()

	isValid, amsg := message.CheckValidMessage(m)
	if isValid == false {
		logger.GetLogger().Println("sync msg validation fails")
		penalizePeer(addr)
		return
	}
	tcpip.ValidRegisterPeer(addr)
	switch string(amsg.GetHead()) {
	case "hi": // getheader

		// Our own 'hi' coming back over the self-connection tells us nothing we do
		// not already know, and acting on it (height claim, header request) makes
		// the node sync against itself. Drop it before anything else.
		if tcpip.IsSelfIP(addr) {
			return
		}

		txn := amsg.(message.TransactionsMessage).GetTransactionsBytes()

		// Before anything else, and above all before the peer discovery below:
		// this handler dials the addresses in PP before it ever reads LH/LB, so a
		// check placed next to the height logic would reject the peer's height
		// but adopt its network first.
		if ok, reason := peerGenesisAccepted(txn); !ok {
			if shouldLogRejection(addr) {
				// One line carrying both the action and its reason. Reporting
				// the drop without the reason — which is what happened while
				// DropTopicConnection logged for itself — reads as a network
				// fault and sends the operator looking at connectivity, when
				// the peer is simply on another chain and the fix is to reset
				// its database.
				logger.GetLogger().Printf("WARNING: dropping sync connection to %v: %s "+
					"(further drops of this peer are not logged for %v)", addr, reason, genesisRejectionLogInterval)
			}
			tcpip.DropTopicConnection(tcpip.SyncTopic, ref)
			return
		}

		var topicip [6]byte
		var ip4 [4]byte
		// The advertiser's share is counted per transport IP: every node id
		// behind one address shares it (NP-H12).
		advertiser, ok := tcpip.RealIPForHandle(addr)
		if !ok {
			advertiser = addr
		}
		// Audit 2026-12-15 B3: discovery goes on while we hold outbound
		// links to fewer than MaxPeersConnected addresses the network told
		// us about. Inbound connections do not count: whoever fills our
		// inbound side must not stop us from finding honest peers.
		if tcpip.DiscoveredOutboundPeers() < common.MaxPeersConnected {
			peers := txn[[2]byte{'P', 'P'}]
			// S2-04: honest peers share at most MaxPeersSharedInHi addresses;
			// each one here starts three dial lifecycles, so a longer list
			// would let one message open thousands of sockets.
			if len(peers) > common.MaxPeersSharedInHi {
				peers = peers[:common.MaxPeersSharedInHi]
			}

			for _, ip := range peers {
				if len(ip) != 4 {
					continue
				}
				copy(ip4[:], ip)
				copy(topicip[2:], ip)
				copy(topicip[:2], tcpip.NonceTopic[:])
				if bytes.Equal(ip4[:], addr[:]) {
					continue
				}
				// A peer may advertise an address of ours - loopback above all,
				// which every node has and which means "itself" to whoever reads
				// it. Dialling it would connect us to our own listener and fill
				// the peer set with a phantom peer that is really us.
				if tcpip.IsSelfIP(ip4) {
					continue
				}
				// NP-H12: only globally routable addresses are dialled on a
				// peer's say-so (LAN/loopback/reserved ranges would aim the node
				// at its own network), unless whitelisted, operator-configured
				// or ALLOW_PRIVATE_PEERS=true.
				if !tcpip.DiscoveredPeerDialable(ip4) {
					continue
				}
				// Connection maps are keyed by peer handle, so "is this address
				// already connected" must translate through the handle table.
				connectingPeersMutex.Lock()
				// Discovery chose it: its reconnect notifications may dial
				// (tcpip.MayDial), within the outbound limit.
				tcpip.MarkChosenPeer(ip4)
				copy(topicip[:2], tcpip.NonceTopic[:])
				if !tcpip.IsTransportConnected(tcpip.NonceTopic, ip4) && !tcpip.IsIPBanned(ip4) && !dialPending(topicip) && reserveDialSlot(advertiser) {
					connectingPeers[topicip] = advertiser
					go func(pip [4]byte, key [6]byte) {
						nonceServices.StartSubscribingNonceMsg(pip)
						connectingPeersMutex.Lock()
						delete(connectingPeers, key)
						connectingPeersMutex.Unlock()
					}(ip4, topicip)
				}
				copy(topicip[:2], tcpip.SyncTopic[:])
				if !tcpip.IsTransportConnected(tcpip.SyncTopic, ip4) && !tcpip.IsIPBanned(ip4) && !dialPending(topicip) && reserveDialSlot(advertiser) {
					connectingPeers[topicip] = advertiser
					go func(pip [4]byte, key [6]byte) {
						StartSubscribingSyncMsg(pip)
						connectingPeersMutex.Lock()
						delete(connectingPeers, key)
						connectingPeersMutex.Unlock()
					}(ip4, topicip)
				}
				copy(topicip[:2], tcpip.TransactionTopic[:])
				if !tcpip.IsTransportConnected(tcpip.TransactionTopic, ip4) && !tcpip.IsIPBanned(ip4) && !dialPending(topicip) && reserveDialSlot(advertiser) {
					connectingPeers[topicip] = advertiser
					go func(pip [4]byte, key [6]byte) {
						transactionServices.StartSubscribingTransactionMsg(pip)
						connectingPeersMutex.Lock()
						delete(connectingPeers, key)
						connectingPeersMutex.Unlock()
					}(ip4, topicip)
				}
				connectingPeersMutex.Unlock()
				if tcpip.GetPeersCount() > common.MaxPeersConnected {
					break
				}
			}
		}
		lhb, okLH := firstItemOfLen(txn, [2]byte{'L', 'H'}, 8)
		lbb, okLB := firstItemOfLen(txn, [2]byte{'L', 'B'}, common.HashLength)
		if !okLH || !okLB {
			logger.GetLogger().Printf("malformed hi from %v: missing/short height or block-hash tag; dropping", addr)
			return
		}
		lastOtherHeight := common.GetInt64FromByte(lhb)
		lastOtherBlockHashBytes := lbb

		// Record this peer's height claim for consensus tracking
		recordPeerHeightClaim(addr, lastOtherHeight, lastOtherBlockHashBytes)
		// Refresh the network height the header requests below aim at.
		updateSyncTarget()

		// Periodically cleanup expired claims
		go cleanupExpiredClaims()

		// IsBehindNetwork no longer reads claims (NETWORK-01): it is true only
		// below the operator's HEIGHT_OF_NETWORK or while headers we verified
		// above our tip are live, so nothing in this message can make it so.
		if common.IsBehindNetwork() {
			common.IsSyncing.Store(true)
		}

		// While a batch is being verified or applied (syncProcessMutex held),
		// a 'hi' contributes exactly one thing: the claim recorded above.
		// Reacting further — chain comparison, header requests — would make the
		// peer resend multi-MB sh batches into the same link the in-flight
		// batch's transactions are arriving on, and pile more sh handlers onto
		// the mutex queue. Requests resume the moment the batch is done.
		if !syncProcessMutex.TryLock() {
			return
		}
		syncProcessMutex.Unlock()

		if lastOtherHeight == h {
			services.AdjustShiftInPastInReset(lastOtherHeight)
			lastBlockHashBytes, err := blocks.LoadHashOfBlock(h)
			if err != nil {
				logger.GetLogger().Println("cannot load block hash at height", h, ":", err)
				return
			}
			if !bytes.Equal(lastOtherBlockHashBytes, lastBlockHashBytes) {
				SendGetHeaders(addr, lastOtherHeight)
			}
			if !common.IsBehindNetwork() {
				common.IsSyncing.Store(false)
			}
			return
		} else if lastOtherHeight < h {
			services.AdjustShiftInPastInReset(lastOtherHeight)
			if !common.IsBehindNetwork() {
				common.IsSyncing.Store(false)
			}
			return
		}

		// When others claim a longer chain - validate before syncing. A claim
		// only makes us ASK (NETWORK-01): IsSyncing is set by the answer, once
		// its headers verify above our tip (the "sh" case), never by the claim.
		shouldSync, validatedHeight := shouldSyncToHeight(lastOtherHeight, h)
		if !shouldSync {
			logger.GetLogger().Printf("Ignoring height claim %d from %v - not validated", lastOtherHeight, addr)
			return
		}

		SendGetHeaders(addr, validatedHeight)
		return
	case "sh":
		// Serialize sync batch processing — only one "sh" handler at a time
		syncProcessMutex.Lock()
		defer syncProcessMutex.Unlock()
		// Re-read height after acquiring lock since another batch may have advanced it
		h = common.GetHeight()

		txn := amsg.(message.TransactionsMessage).GetTransactionsBytes()
		// X-2 (AUD5-3A-10): the indices are read and the headers only
		// counted; the request check runs before a single header is decoded,
		// so a batch we never asked this peer for costs a map lookup. An
		// unsolicited batch is dropped without a charge: an honest answer
		// arrives "unsolicited" once its request's TTL lapsed or a fifth
		// request pushed it out (maxOutstandingHeaderRequests).
		indices := []int64{}
		for _, t := range txn[[2]byte{'I', 'H'}] {
			// GetInt64FromByte panics on a slice shorter than 8 bytes;
			// skip a malformed index item rather than crash the handler
			// (QWID-2026-17).
			if len(t) < 8 {
				logger.GetLogger().Printf("malformed sh from %v: short index item (%d bytes); skipping", addr, len(t))
				continue
			}
			indices = append(indices, common.GetInt64FromByte(t))
		}
		headerItems := txn[[2]byte{'H', 'V'}]
		hmax := common.GetHeightMax()
		forkAnswer := false
		// carried: what this peer showed of its branch before we asked it for
		// the headers that locate the fork point (audit 2026-12-04 H2).
		var carried *branchEvidence
		// requestAt: when the request this answer matched was made; only an
		// answer to a request made since the catch-up grace opened may end
		// it (stage 3B ruling R16).
		var requestAt time.Time
		if len(indices) > 0 && len(indices) == len(headerItems) {
			first, last := indices[0], indices[0]
			for _, i := range indices {
				first, last = min(first, i), max(last, i)
			}
			// S2-01: act only on the answer to a request we sent this peer.
			var ok bool
			ok, forkAnswer, carried, requestAt = takeHeaderRequestWithEvidence(addr, first, last)
			if !ok {
				logger.GetLogger().Printf("ignoring unsolicited sh from %s (heights %d..%d)", tcpip.PeerLabel(addr), first, last)
				return
			}
		}
		if len(indices) == 0 || len(headerItems) == 0 || len(indices) != len(headerItems) {
			logger.GetLogger().Println("empty blocks received from peer - possible fake height claim")
			penalizePeer(addr)
			// An empty answer to our request from the peer the catch-up
			// grace waits for: it has nothing above us (NETWORK-01) - but
			// only for a request made since the grace opened (stage 3B
			// design section 5 item 3). Matched to an older request the
			// answer may be stale or delayed: the record is used up, the
			// grace keeps running.
			if at, ok := takeAnyHeaderRequest(addr); ok {
				common.EndCatchUpGraceAnswering(addr, at)
			}
			// Exit sync if we have no progress
			if !common.IsBehindNetwork() {
				common.IsSyncing.Store(false)
			}
			return
		}
		// Only now, for the answer to our request, are the headers decoded.
		blcks := make([]blocks.Block, 0, len(headerItems))
		for _, t := range headerItems {
			shHeadersDecoded.Add(1)
			block, err := blocks.Block{}.GetFromBytes(t)
			if err != nil {
				logger.GetLogger().Println("cannot unmarshal header:", err)
				return
			}
			blcks = append(blcks, block)
		}
		// F-SYNC-01: a batch is one run of consecutive heights. The passes
		// below decide by height what was verified, so a repeated or
		// unordered index let a block that failed verification be applied.
		if len(indices) > 0 && len(indices) == len(blcks) && !batchIndicesConsecutive(indices) {
			logger.GetLogger().Printf("sh from %s lists heights out of order - dropping the batch", tcpip.PeerLabel(addr))
			penalizePeer(addr)
			return
		}
		// The answer to a fork-resolution request lies below our tip by design:
		// it is how the fork point is located (audit F3-03). Such a request is
		// sent only after this peer served blocks above our height, so letting
		// it through does not trade our chain for a shorter one.
		// Equal height: the better of two competing tips wins (F-CONS-01). Our
		// block is kept until the peer's replaces it (services.RewindForFork).
		if indices[len(indices)-1] == h && !forkAnswer && betterTipAtOurHeight(blcks[len(blcks)-1], h) {
			logger.GetLogger().Printf("block %d from %s wins over ours at equal height - rewinding one block to take it",
				h, tcpip.PeerLabel(addr))
			// A refused rewind touched nothing: the fork is abandoned, the
			// node goes on at h (AUD5-3A-4, never a stop).
			better := blcks[len(blcks)-1]
			if services.RewindForFork(h-1, services.ForkAdoption{Required: h, ForkBlock: better.BlockHash.GetBytes(), ForkHeight: h}) {
				services.NoteFruitless(producerAccount(better), better.BlockHash, fmt.Sprintf("rewound for its block %d", h))
			}
			return
		}
		if indices[len(indices)-1] <= h && !forkAnswer {
			logger.GetLogger().Println("shorter other chain")
			// Peer claimed higher but sent lower blocks - suspicious. If it is
			// the peer the catch-up grace waits for, this answer to our request
			// shows it has nothing above us: the catch-up is over (NETWORK-01)
			// - if the request was made since the grace opened (ruling R16);
			// a late answer to an earlier one leaves it running.
			common.EndCatchUpGraceAnswering(addr, requestAt)
			if !common.IsBehindNetwork() {
				common.IsSyncing.Store(false)
			}
			return
		}
		if indices[0] > h+1 {
			logger.GetLogger().Println("too far blocks from peer - gap in chain")
			// Don't ban, but exit sync if this was the only claim
			if !common.IsBehindNetwork() {
				common.IsSyncing.Store(false)
			}
			return
		}
		// check blocks
		was := false
		hashesMissingAll := [][]byte{}
		// The producing account of each run header with missing bodies,
		// listed for those bodies when they are requested (NETWORK-02).
		var runListings []runListing
		lastGoodBlock := indices[0]
		// timing accumulates per-phase durations for this batch, so a slow sync
		// names the phase that eats the time instead of leaving it to guesswork.
		timing := batchTiming{start: time.Now()}
		// verifiedUpTo is the highest new block in this batch that passed
		// verification. Blocks past it must not be applied: this phase checks the
		// whole batch against pre-batch state, while state a block introduces
		// (validator pubkeys via ProcessBlockPubKey, for one) only lands when that
		// block is applied. It stays at h when nothing new verified.
		verifiedUpTo := h
		// completeUpTo is the top of the contiguous run starting at our own tip for
		// which we hold every transaction, i.e. how far this batch can be verified
		// at all. It stays at h when nothing new is complete.
		completeUpTo := h
		merkleTries := map[int64]*transactionsPool.MerkleTree{}
		// aheadTop is the top of the linkedHeader run above our tip
		// (verifiedAheadTop), worked out once per batch when first needed;
		// aheadBodies are the hashes its headers list.
		var (
			aheadKnown  bool
			aheadTop    int64
			aheadBodies []common.Hash
			// The fallback header's missing bodies (its expectations are in
			// the sender's fallback slot), and every hash the headers this
			// batch may fetch for list.
			fallbackHeader        common.Hash
			fallbackMissingHashes [][]byte
			listedAll             [][]byte
		)
		// One deferred sweep instead of a defer per verified block (S2-11).
		defer func() {
			for _, mt := range merkleTries {
				mt.Destroy()
			}
		}()

		// First pass, cheap hash lookups only: detect a fork against the part of
		// the batch we already have, and take a census of the transactions we are
		// missing across the WHOLE batch. Verifying a block whose transactions are
		// absent yields failures that look like consensus violations but are only
		// missing data, so nothing may be verified before this pass is done.
		for i := 0; i < len(blcks); i++ {
			index := indices[i]
			if index <= 0 {
				continue
			}
			block := blcks[i]
			if index <= h {
				hashOfMyBlockBytes, err := blocks.LoadHashOfBlock(index)
				if err != nil {
					services.AdjustShiftInPastInReset(hmax)
					common.ShiftToPastMutex.RLock()
					// Nothing was applied here: a refused rewind leaves the
					// state intact and is never a stop (AUD5-3A-4).
					_ = services.ResetAccountsAndBlocksSync(index - common.ShiftToPastInReset)
					common.ShiftToPastMutex.RUnlock()
					logger.GetLogger().Println("cannot load block hash at index", index, "- reset done")
					return
				}
				if bytes.Equal(block.BlockHash.GetBytes(), hashOfMyBlockBytes) {
					lastGoodBlock = index
					continue
				}
				logger.GetLogger().Printf("Block hash mismatch at index %d - potential fork detected", index)
				// S2-01, audit 2026-12-04 H2: rewinding deletes blocks, so the
				// competing block must prove itself first - valid on our own
				// parent, from an eligible producer (verifyCompetingBlock) - and
				// its branch must beat ours: longer, or as long and better
				// (strongerBranch). Only then do we move back, to that common
				// ancestor, keeping our blocks until the branch passes our old
				// height (services.RewindForFork).
				if forkTooDeep(index, h) {
					logger.GetLogger().Printf("competing block %d from %s lies more than %d blocks below our tip %d - not adopting a fork that deep",
						index, tcpip.PeerLabel(addr), common.MaxForkRewindDepth, h)
					services.ClearForkWalkHold(addr, time.Now())
					return
				}
				switch verifyCompetingBlock(block, index) {
				case forkVerified:
					// The walk's difficulty anchors below the fork block
					// are ours: it sits on our block index-1. Nothing is
					// deferred here, so the tip rests on judged difficulty
					// only (stage 3E section 4.2).
					peerTip, _ := branchTipFrom(blcks, indices, i, carried, storedTimesBelow(index-1))
					adopt, stronger := strongerBranch(block, index, peerTip, h)
					if n := producerAccount(block); services.PassOver(n, peerTip, h) {
						logger.Limited().Printf("competing branch from %s at %d starts with a block of delegated account %d, whose blocks brought nothing lately, and reaches only %d - not rewinding for it",
							tcpip.PeerLabel(addr), index, n, peerTip)
						services.ClearForkWalkHold(addr, time.Now())
						return
					}
					if !stronger {
						logger.GetLogger().Printf("competing branch from %s at %d reaches only %d, not stronger than ours at %d - not rewinding",
							tcpip.PeerLabel(addr), index, peerTip, h)
						services.ClearForkWalkHold(addr, time.Now())
						return
					}
					if !services.RewindForFork(index-1, adopt) {
						// Refused before anything was touched: the state is
						// intact, the fork abandoned (AUD5-3A-4).
						services.ClearForkWalkHold(addr, time.Now())
						return
					}
					services.NoteFruitless(producerAccount(block), block.BlockHash, fmt.Sprintf("rewound for its block %d", index))
					logger.GetLogger().Println("verified fork at index", index, "- rewound to the common ancestor", index-1)
				case forkDeeper:
					ev := evidenceFrom(blcks, indices, i, carried)
					if ev.tip < h {
						logger.GetLogger().Printf("competing branch from %s reaches only %d, below our %d - not looking for its fork point",
							tcpip.PeerLabel(addr), ev.tip, h)
						services.ClearForkWalkHold(addr, time.Now())
						return
					}
					// The fork point lies below index-1: past the cap once
					// index-1 is at it.
					if forkTooDeep(index-1, h) {
						logger.GetLogger().Printf("the fork with %s lies more than %d blocks below our tip %d - not looking for it",
							tcpip.PeerLabel(addr), common.MaxForkRewindDepth, h)
						services.ClearForkWalkHold(addr, time.Now())
						return
					}
					from := max(index-1-common.NumberOfHashesInBucket, h-common.MaxForkRewindDepth, 0)
					logger.GetLogger().Printf("competing block %d from %s does not link to our block %d - asking for headers from %d",
						index, tcpip.PeerLabel(addr), index-1, from)
					// A branch longer than ours: stop growing ours while its
					// fork point is located, or our new blocks overtake the
					// evidence at every step of the walk (forkWalkHold.go).
					if ev.tip > h {
						services.HoldProductionForForkWalk(addr, ev.tip, time.Now())
					}
					sendForkHeaderRequest(addr, from, h, ev)
				case forkRefused:
					// Our state's verdict, not the block's (AUD-FINAL I1): no
					// penalty, or a node that gave up on the network's branch
					// would ban every honest peer serving it.
					logger.GetLogger().Printf("competing block %d from %s refused on our own state - not rewinding", index, tcpip.PeerLabel(addr))
					services.ClearForkWalkHold(addr, time.Now())
					warnIfMajorityBranchRefused(blcks[i:], index)
				default:
					logger.GetLogger().Printf("competing block %d from %s fails verification - not rewinding", index, tcpip.PeerLabel(addr))
					services.ClearForkWalkHold(addr, time.Now())
					penalizeForkSource(addr)
				}
				return
			}
			// SYNC-LB1: a fork rewind left this block's branch for a longer
			// one; taking it back at once undoes the rewind before the
			// adopted branch arrives (services.IsLeftBranchBlock).
			if index == h+1 && services.IsLeftBranchBlock(index, block.BlockHash.GetBytes()) {
				logger.Limited().Printf("block %d from %s is the one a fork rewind just left for a longer branch - waiting for that branch (at most %v without progress)",
					index, tcpip.PeerLabel(addr), services.ForkAdoptionWindow)
				return
			}
			// S2-05: act on a new block's transaction list only if its header is
			// authentic. Otherwise any batch could fill the missing-tx
			// bookkeeping with arbitrary hashes and fan bt requests out to every
			// peer. Stopping here also stops completeUpTo: an unverifiable
			// block is not applied this round.
			var parent blocks.Block
			if i > 0 && indices[i-1] == index-1 {
				parent = blcks[i-1]
			} else if index-1 == h {
				parent, err = blocks.LoadBlock(h)
				if err != nil {
					logger.GetLogger().Printf("cannot load our tip %d: %v", h, err)
					break
				}
			} else {
				break
			}
			// A list CheckBaseBlock refuses (over MaxTransactionsPerBlock
			// hashes, or one twice) is the sender's fault: charged once,
			// and the batch is cut here (stage 2C task 9).
			if err := blocks.ValidateBlockTxHashes(block.TransactionsHashes); err != nil {
				logger.GetLogger().Printf("header %d from %s: %v - not acting on its transaction list", index, tcpip.PeerLabel(addr), err)
				penalizeBatchSource(addr)
				break
			}
			if !authenticBatchHeader(block, index, parent) {
				logger.GetLogger().Printf("header %d from %s is not authentic - not acting on its transaction list", index, tcpip.PeerLabel(addr))
				break
			}
			// Stage 2C task 9: bodies are fetched for the header right above
			// our tip on the check above and its producer's eligibility on
			// our live tip state (fallbackProducer, R2-NETWORK-04) - our
			// snapshots above the tip may be unable to judge later producers
			// or the lottery, and without its bodies we could never advance -
			// and above it only for the run of headers that pass linkedHeader
			// (lottery, eligible producer).
			if !aheadKnown {
				aheadTop, aheadBodies = verifiedAheadTop(blcks, indices, h)
				aheadKnown = true
			}
			// The fallback header's expectations go to the sender's one
			// fallback slot (a connected sync peer's), never to the capped
			// run set, which fallback headers could otherwise fill.
			fallback := index == h+1 && index > aheadTop
			// No slot (the sender's source holds no sync connection right
			// now, or its slot took a different header less than 15 s ago
			// on our unchanged tip - fix round 3 - or the record cap is
			// full) only matters when something is missing: a complete
			// header needs no expectation (fix round 2).
			slotRefusal := transactionServices.FallbackTaken
			eligible := true
			if fallback {
				// R2-NETWORK-04: only a header whose producer application
				// would admit on our tip state opens a slot.
				var payer int
				if payer, eligible = fallbackProducer(addr, block, h); eligible {
					slotRefusal = transactionServices.RegisterFallbackBodies(addr, block.BlockHash, transactionServices.FallbackTip{Height: h, Hash: parent.BlockHash}, payer, block.TransactionsHashes)
				}
			}
			if index > h+1 && index > aheadTop {
				_, eligible = fallbackProducer(addr, block, h)
			}
			slotted := fallback && eligible && slotRefusal == transactionServices.FallbackTaken
			if fallback && !slotted {
				// Refused: addr's request record goes unless it is for the
				// header its slot still serves (fix round 4).
				fallbackRequestPending(addr)
			}
			if !eligible {
				// Not complete even with every body present: the verify pass
				// would check up to 509 proofs and attestations of the block,
				// signed by any registered key, before the batch judge refused
				// its producer - uncharged when it names another state root.
				// The judge is asked now: it charges as it would have. A
				// header above h+1 is not judged on a state not its parent's.
				if fallback && !anyBodyMissing(block) {
					common.BlockMutex.Lock()
					batchProducerOK(addr, blcks, indices, h)
					common.BlockMutex.Unlock()
				}
				break
			}
			mayFetch := slotted || index <= aheadTop
			if mayFetch {
				// Its batch is still being fetched: keep the bodies already
				// stored for it (the D0 sweep's window, within its
				// lifetime); a run header takes them over from any slot.
				if fallback {
					transactionServices.RenewSolicitedBodies(block.TransactionsHashes)
				} else {
					transactionServices.RenewRunBodies(block.TransactionsHashes)
				}
				for _, th := range block.TransactionsHashes {
					listedAll = append(listedAll, th.GetBytes())
				}
			}
			// A header whose bodies are not fetched only needs to know
			// whether one is missing - then the batch stops here - so its
			// scan stops at the first; a complete one still counts as
			// complete (fix round 2).
			if !mayFetch {
				if anyBodyMissing(block) {
					if fallback {
						logger.GetLogger().Printf("header %d from %s: no fallback slot (%v) - not fetching its missing transactions",
							index, tcpip.PeerLabel(addr), slotRefusal)
					} else {
						logger.GetLogger().Printf("header %d from %s is not in the verified run above our tip %d - not fetching its missing transactions",
							index, tcpip.PeerLabel(addr), h)
					}
					break
				}
			} else if hashesMissing := missingBodies(block); len(hashesMissing) > 0 {
				if fallback {
					logger.GetLogger().Printf("Block %d (fallback, signature and link only) is missing %d transaction(s), first: %x",
						index, len(hashesMissing), hashesMissing[0][:8])
					fallbackHeader, fallbackMissingHashes = block.BlockHash, hashesMissing
					continue
				}
				logger.GetLogger().Printf("Block %d is missing %d transaction(s), first: %x",
					index, len(hashesMissing), hashesMissing[0][:8])
				runListings = append(runListings, runListing{payer: producerAccount(block), hashes: hashesMissing,
					head: index == h+1, block: block, tip: parent.BlockHash})
				hashesMissingAll = append(hashesMissingAll, hashesMissing...)
				continue
			}
			if index == completeUpTo+1 {
				completeUpTo = index
			}
		}

		// NETWORK-01: headers of this batch that extend our tip and verify -
		// signature, link, lottery, eligible producer - are proof that the
		// network is ahead, which no claim is. They, not the peer's 'hi', put
		// the node in sync mode and stop production, until VerifiedAheadTTL
		// passes without progress on them or our height reaches them (then
		// the catch-up grace below). Set before the missing
		// transactions are requested: their bodies arrive while syncing.
		if !aheadKnown {
			aheadTop, aheadBodies = verifiedAheadTop(blcks, indices, h)
		}
		if top, bodies := aheadTop, aheadBodies; top > h {
			accepted := func() bool {
				common.BlockMutex.Lock()
				defer common.BlockMutex.Unlock()
				if !batchProducerOK(addr, blcks, indices, h) {
					return false
				}
				first := blcks[slices.Index(indices, h+1)]
				producer := producerAccount(first)
				services.SettleHold()
				if services.PassOver(producer, top, h) {
					return true // set aside just now: its header holds nothing
				}
				common.SetVerifiedAheadOf(producer, first.BlockHash, requestAt, top, common.VerifiedAheadNow().Add(common.VerifiedAheadTTL), bodies...)
				// These headers may have been refused for another producer's
				// record: the wait is for the record that stands.
				if holder, waited, live := common.VerifiedAheadOf(); live {
					services.NoteHold(holder, waited, h+1)
					common.IsSyncing.Store(true)
					syncModeFromEvidence.Store(true)
				}
				return true
			}()
			if !accepted {
				return
			}

		}

		// Ask for everything this batch needs in one round trip, so the next batch
		// can be verified and applied whole instead of crawling forward one block
		// per message. Requests are throttled per hash and escalate to other
		// peers when the batch sender keeps not answering (missingtx.go).
		if len(hashesMissingAll) > 0 || len(fallbackMissingHashes) > 0 {
			if len(hashesMissingAll) > 0 {
				floor := configuredServer(addr)
				var ask [][]byte
				for _, l := range runListings {
					// A header above our tip whose producer cannot take one
					// more maximal block on the run is not asked for: storage
					// would refuse the bodies. Inclusion and the sweep release
					// the charge, and the next batch asks. The header right
					// above our tip is not skipped. When the fallback slot
					// cannot take it either, its run request stays; a slot
					// already standing on it holds its own bodies' charges
					// and keeps it.
					short := transactionsPool.PoolsTx.PayerRoomShort(l.payer, true, floor)
					if !l.head && short {
						continue
					}
					taken := transactionServices.ListRunBodies(l.payer, floor, l.hashes)
					if l.head && (len(taken) < len(l.hashes) || runRoomShort(floor) || short) &&
						(transactionServices.FallbackSlotHolds(addr, l.block.BlockHash) ||
							!transactionsPool.PoolsTx.PayerRoomShort(l.payer, false, false)) &&
						runHeadToSlot(addr, l, h) {
						transactionServices.ForgetExpectedTxBodies(taken)
						fallbackHeader, fallbackMissingHashes = l.block.BlockHash, l.hashes
						continue
					}
					ask = append(ask, l.hashes...)
				}
				if len(ask) > 0 {
					requestMissingTxs(ref, ask, h)
				}
			}
			// A fallback header is the one above our tip, so its bodies are
			// asked for even when the producer's fallback allowance cannot
			// take a maximal block. That request is its only fetch; the
			// answer is stored once inclusion or the sweep releases the charge.
			if len(fallbackMissingHashes) > 0 {
				requestFallbackTxs(ref, fallbackHeader, fallbackMissingHashes, h)
			}
			if completeUpTo <= h {
				logger.GetLogger().Println("Waiting for missing transactions before continuing sync")
				return
			}
			// Do not stand still while the peer answers: the blocks we do hold form
			// a contiguous run from our tip, so they can be applied right away.
			logger.GetLogger().Printf("Requested missing transactions - applying the complete run up to %d meanwhile", completeUpTo)
		} else {
			// Nothing missing in this batch - what it was chasing arrived.
			// Clearing its bookkeeping makes a future re-miss of the same hash
			// start a fresh escalation cycle instead of inheriting a stale
			// count. Only its own: other batches' requests stay in flight.
			clearMissingTxFor(addr, listedAll)
		}

		// The run of batch blocks verified so far starts at batchRunStart,
		// on our stored block below it (batchBelow).
		var (
			batchRunStart int
			batchBelow    blocks.TimeSource
		)
		for i := 0; i < len(blcks); i++ {
			header := blcks[i].GetHeader()
			index := indices[i]

			if index <= 0 || index <= h {
				continue
			}
			if index > completeUpTo {
				break
			}
			block := blcks[i]
			oldBlock := blocks.Block{}
			// parentFromPeer records where oldBlock came from; `was` is flipped inside
			// the else branch, so it cannot answer that question after the fact.
			parentFromPeer := was
			if was {
				oldBlock = blcks[i-1]
			} else {
				oldBlock, err = blocks.LoadBlock(index - 1)
				if err != nil {
					logger.GetLogger().Printf("ERROR: Failed to load previous block for index %d: %v", index-1, err)
					return
				}
				was = true
				// The batch's difficulty anchors: its own blocks above
				// our stored block index-1, then our stored chain (stage
				// 3E section 4.2) - block k+1 is judged before block k is
				// stored.
				batchRunStart = i
				batchBelow = checkTimes(oldBlock)
			}

			// Special logging for second block
			if index == 1 {
				logger.GetLogger().Printf("=== Processing second block in sync service ===")
				logger.GetLogger().Printf("Current height: %d", h)
				logger.GetLogger().Printf("Second block hash: %x", block.BlockHash.GetBytes())
				logger.GetLogger().Printf("Second block previous hash: %x", block.GetHeader().PreviousHash.GetBytes())
				logger.GetLogger().Printf("Genesis block hash: %x", oldBlock.BlockHash.GetBytes())
				logger.GetLogger().Printf("Is initial sync: %v", h == 0)
				logger.GetLogger().Printf("Block verification path: %s", "sync")
				logger.GetLogger().Printf("Block source: %s", func() string {
					if was {
						return "from received blocks"
					}
					return "from storage"
				}())

				// Check if block exists in storage
				storedBlock, err := blocks.LoadBlock(1)
				if err == nil {
					logger.GetLogger().Printf("Second block already in storage - Hash: %x", storedBlock.BlockHash.GetBytes())
					logger.GetLogger().Printf("Second block in storage previous hash: %x", storedBlock.GetHeader().PreviousHash.GetBytes())
					if !bytes.Equal(storedBlock.BlockHash.GetBytes(), block.BlockHash.GetBytes()) {
						logger.GetLogger().Printf("WARNING: Second block hash mismatch between received and stored")
						logger.GetLogger().Printf("Stored hash: %x", storedBlock.BlockHash.GetBytes())
						logger.GetLogger().Printf("Received hash: %x", block.BlockHash.GetBytes())
					}
				} else {
					logger.GetLogger().Printf("No second block found in storage")
				}
			}

			// Hash dumps only on mismatch - four hex lines per verified block told
			// us nothing when everything was fine.
			if !bytes.Equal(block.GetHeader().PreviousHash.GetBytes(), oldBlock.BlockHash.GetBytes()) {
				logger.GetLogger().Printf("ERROR: Block %d previous hash mismatch - Expected: %x, Got: %x",
					index,
					oldBlock.BlockHash.GetBytes(),
					block.GetHeader().PreviousHash.GetBytes())
			}

			if header.Height != index {
				logger.GetLogger().Printf("ERROR: Height mismatch - Block header height: %d, Expected index: %d", header.Height, index)
				// S2-01: a mislabelled header is the sender's error, not evidence
				// about our chain - never a reason to rewind.
				penalizePeer(addr)
				return
			}

			verifyStart := time.Now()
			merkleTrie, err := checkBatchBlock(block, oldBlock, blocks.ChainTimes(blcks[batchRunStart:i], batchBelow))
			timing.verify += time.Since(verifyStart)
			// This node could not read its own storage (AUD5-3A-3), or its
			// stored chain moved under the batch (another handler's fork
			// rewind or kept-suffix restore, ErrAnchorUnavailable from the
			// stored source; stage 3E fix round 1): the block is left
			// unjudged - nobody charged, no fork request - and the batch
			// stops here; the verified prefix applies and the next round
			// judges this block again.
			if errors.Is(err, blocks.ErrLocalStorage) || errors.Is(err, blocks.ErrAnchorUnavailable) {
				merkleTrie.Destroy()
				why := "local storage fault"
				if errors.Is(err, blocks.ErrLocalStorage) {
					noteSyncLocalFault(err)
				} else {
					why = "our stored chain moved"
					logger.GetLogger().Printf("block %d: our stored chain moved under the batch (%v) - judged again in the next round", index, err)
				}
				if verifiedUpTo > h {
					logger.GetLogger().Printf("stopping batch at block %d (%s) - applying verified blocks up to %d first", index, why, verifiedUpTo)
					break
				}
				return
			}
			if err != nil {
				merkleTrie.Destroy()
				logger.GetLogger().Printf("ERROR: Base block verification failed for block %d: %v", index, err)
				// A block verified here may depend on state that an earlier block of
				// this same batch only writes when it is applied - a validator pubkey
				// registered by ProcessBlockPubKey being the common case, without
				// which oracle proof authentication cannot check a signature. So when
				// we already have a verified prefix, stop the batch and apply it
				// rather than declaring a fork: the next round re-checks this block
				// against the state the prefix produced.
				if verifiedUpTo > h {
					logger.GetLogger().Printf("stopping batch at block %d - applying verified blocks up to %d first", index, verifiedUpTo)
					break
				}
				// S2-01: nothing here rewinds on its own any more. A block that does
				// not link to our tip means the fork point lies at or below our
				// height: ask for earlier headers, so the first pass above finds
				// it and verifies the competing block before anything is deleted.
				// Any other failure is the sender's: its block is invalid.
				if !parentFromPeer && !bytes.Equal(block.GetHeader().PreviousHash.GetBytes(), oldBlock.BlockHash.GetBytes()) {
					from := max(h-common.NumberOfHashesInBucket, 0)
					logger.GetLogger().Printf("block %d does not link to our tip %d - asking %s for headers from %d", index, index-1, tcpip.PeerLabel(addr), from)
					ev := evidenceFrom(blcks, indices, i, carried)
					if ev.tip > h {
						services.HoldProductionForForkWalk(addr, ev.tip, time.Now())
					}
					sendForkHeaderRequest(addr, from, index, ev)
				} else {
					penalizePeer(addr)
				}
				return

			}
			merkleTries[index] = merkleTrie
			verifiedUpTo = index
		}

		if verifiedUpTo <= h {
			logger.GetLogger().Println("nothing new could be verified in this batch")
			return
		}
		common.BlockMutex.Lock()
		defer common.BlockMutex.Unlock()
		if !batchProducerOK(addr, blcks, indices, h) {
			return
		}
		common.IsSyncing.Store(true)
		logger.GetLogger().Println("Starting final block processing and fund transfers")

		defer func() {
			// Leave sync mode only when no longer behind. Between the batches
			// of a long catch-up the catch-up grace keeps the node behind
			// (StartCatchUpGrace below); a peer's claim does not (NETWORK-01).
			if !common.IsBehindNetwork() {
				common.IsSyncing.Store(false)
			}
		}()
		// One D0 sweep for the whole batch, at its end (under BlockMutex:
		// deferred after the lock, so it runs before the unlock).
		defer transactionsPool.BeginBlockBatch()()

		// Persist the account/staking/EVM state once per BATCH, not once per
		// block. Accounts carry their full per-account transaction history and
		// staking accounts their full reward detail, so a snapshot marshals
		// O(chain history) bytes - at height ~100k that took ~1.9s per block,
		// which was nearly all of the sync time. The reset/startup machinery
		// walks down to the closest stored snapshot (restorableHeight,
		// consistentRewindTarget, checkMainChain), so batch-end-only snapshots
		// stay restorable; a crash mid-batch costs at most one re-fetched batch
		// (bucket size << MaxStartupRewind). Registered as a defer so every
		// exit path that applied blocks persists; when a mid-batch error reset
		// the state, the height no longer matches the last applied block and
		// the store is correctly skipped - the reset already stored/loaded a
		// consistent state of its own.
		// Nothing is stored after a block that failed (timing.storeSnapshot).
		defer func() {
			hNow := common.GetHeight()
			if !timing.storeSnapshot(hNow) {
				return
			}
			phase := time.Now()
			// Stage 2D: the EVM persist batch, carrying the state commit
			// marker SC (S9-03), is written LAST - the batch end is a persist
			// point, every restorable rewind target is one. Its failure stops
			// the node (R1/R5).
			phase = time.Now()
			blocks.PersistStateOrDie(hNow)
			timing.evm += time.Since(phase)

			logger.GetLogger().Println("sync batch timing:", timing.summary())
		}()

		// Re-read height after acquiring lock — another goroutine may have advanced it
		h = common.GetHeight()
		was = false
		for i := 0; i < len(blcks); i++ {
			block := blcks[i]
			index := indices[i]
			if index > verifiedUpTo {
				// Beyond the verified prefix: these blocks were never checked, or
				// were checked against state that only exists once this prefix is
				// applied. The next sync round picks them up.
				logger.GetLogger().Printf("Stopping at block %d - beyond the verified prefix (up to %d)", index, verifiedUpTo)
				break
			}
			if block.GetHeader().Height <= lastGoodBlock || index <= h {
				logger.GetLogger().Printf("Skipping already verified block %d", index)
				continue
			}

			oldBlock := blocks.Block{}
			if was == true {
				oldBlock = blcks[i-1]
			} else {
				oldBlock, err = blocks.LoadBlock(index - 1)
				if err != nil {
					logger.GetLogger().Printf("ERROR: Failed to load previous block for index %d: %v", index-1, err)
					return
				}
				was = true
			}

			// Every block above our height+1 (judged by batchProducerOK
			// before IsSyncing was set) is judged on its parent state - the
			// previous batch block, applied - before it is applied
			// (R2-NETWORK-01): a refused producer stops the batch here, with
			// no reset; the deferred persist keeps the blocks applied
			// before it.
			if index > h+1 && !judgeBatchBlock(addr, block, oldBlock) {
				logger.GetLogger().Printf("stopping batch at block %d - its producer is refused; keeping the blocks applied before it", index)
				break
			}
			blockStart := time.Now()
			var fundsDur time.Duration
			fundsErr, storeErr := timing.applyBlock(&block, oldBlock, func() error {
				err := applyBlockFunds(&block, oldBlock, merkleTries[index], false)
				fundsDur = time.Since(blockStart)
				timing.funds += fundsDur
				return err
			}, func() error {
				phase := time.Now()
				err := block.StoreBlock()
				timing.storeBlock += time.Since(phase)
				return err
			})
			if fundsErr != nil {
				logger.GetLogger().Printf("ERROR: Fund transfer failed for block %d: %v", index, fundsErr)
				// Provisional bodies whose signature failed (AUD5-3A-7):
				// dropped without a ban by block application, asked for
				// again from another peer; the block's server is not
				// charged, and the block is retried when they arrive.
				var sigErr *blocks.TxSignatureError
				var reRequested [][]byte
				if errors.As(fundsErr, &sigErr) {
					reRequested = reRequestProvisional(ref, sigErr, producerAccount(block), h)
				}
				hashesMissing := withoutHashes(blocks.IsAllTransactions(block), reRequested)
				if len(hashesMissing) > 0 {
					logger.GetLogger().Printf("Detected %d missing transaction(s) during fund transfer, first: %x",
						len(hashesMissing), hashesMissing[0][:8])
					transactionServices.ListRunBodies(producerAccount(block), configuredServer(addr), hashesMissing)
					requestMissingTxs(ref, hashesMissing, h)
				}
				// Locked variant: common.BlockMutex is held for this whole apply loop.
				// A refused reset after a state change stops the node
				// (AUD5-3A-4); nothing of the batch is stored after it.
				services.ResetAfterFailedBlockLocked(oldBlock.GetHeader().Height, fundsErr)
				if !errors.Is(fundsErr, blocks.ErrLocalStorage) && sigErr == nil {
					services.NoteFruitless(producerAccount(block), block.BlockHash, fmt.Sprintf("block %d: %v", index, fundsErr))
				}
				return
			}
			if storeErr != nil {
				logger.GetLogger().Printf("ERROR: Failed to store block %d: %v", index, storeErr)
				// The block was applied: always a state change.
				services.ResetAfterFailedBlockLocked(oldBlock.GetHeader().Height, fmt.Errorf("storing the block: %w", storeErr))
				return
			}

			logger.GetLogger().Println("Sync New Block success -------------------------------------", block.GetHeader().Height)
			// Its transactions are included: their request bookkeeping goes
			// now, not after missingTxForget (fix round 2).
			dropMissingTxFor(block.TransactionsHashes)
			dropFallbackRequestsFor(block.BlockHash)
			// Accounts/staking/EVM snapshots are stored once per batch in the
			// deferred store above - marshaling the full account history for
			// every single block was where nearly all sync time went.
			common.SetHeight(block.GetHeader().Height)
			// Progress on the verified headers keeps their record alive.
			common.RenewVerifiedAhead()
			services.BlockTaken(producerAccount(block), block.BlockHash, block.GetHeader().Height)

			if slow := time.Since(blockStart); slow > slowBlockThreshold {
				logger.GetLogger().Printf("slow sync block %d: %s total, %s of it in CheckBlockAndTransferFunds",
					index, slow.Truncate(time.Millisecond), fundsDur.Truncate(time.Millisecond))
			}

			// Stats are informational; refreshing them once per batch (below)
			// instead of per block keeps their DB write off the hot path
			// (timing.lastBlock/lastParent, set by applyBlock).
		}

		if timing.applied > 0 {
			sm := statistics.GetStatsManager()
			sm.UpdateStatistics(timing.lastBlock, timing.lastParent)
		}

		// Pipeline: a batch is otherwise requested only when the peer's next
		// 'hi' arrives, which caps sync at one bucket per second no matter how
		// fast this node can verify and apply. Having just applied blocks from
		// this peer, ask it for the next batch right away; requesting only
		// after real progress (and only while still behind) keeps this from
		// ping-ponging when a batch brought nothing new. nextBatchTarget asks
		// only a peer whose live claim is still above us: a claim may make us
		// ask, and IsBehindNetwork, which no longer reads claims, would stop
		// the pipeline after every batch (its verified headers are applied).
		//
		// NETWORK-01: a batch that brought us to the top of the verified
		// headers opens the catch-up grace: we stay behind until this peer
		// answers the next request (nothing above us ends it) or CatchUpGrace
		// passes, so a long catch-up does not count itself synced, and produce,
		// at every batch boundary. The request goes out even without a live
		// claim above us: only its answer can end the grace early.
		grace := common.StartCatchUpGrace(addr)
		if grace {
			syncModeFromEvidence.Store(true)
		}
		if newH := common.GetHeight(); newH > h {
			if target, ok := nextBatchTarget(addr, newH); ok {
				SendGetHeaders(addr, target)
			} else if grace {
				SendGetHeaders(addr, newH+common.NumberOfHashesInBucket)
			}
		}

	case "gh":
		logger.GetLogger().Printf("Received gh (get headers) request from %v", addr)
		txn := amsg.(message.TransactionsMessage).GetTransactionsBytes()

		bhb, okBH := firstItemOfLen(txn, [2]byte{'B', 'H'}, 8)
		ehb, okEH := firstItemOfLen(txn, [2]byte{'E', 'H'}, 8)
		if !okBH || !okEH {
			logger.GetLogger().Printf("malformed gh from %v: missing/short begin/end height; dropping", addr)
			return
		}
		bHeight := common.GetInt64FromByte(bhb)
		eHeight := common.GetInt64FromByte(ehb)
		bHeight, eHeight = clampHeaderSpan(bHeight, eHeight) // NP-M13: bound the requested span
		if eHeight >= bHeight && !allowHeaderServe(addr, eHeight-bHeight+1, time.Now()) {
			logger.GetLogger().Printf("gh from %v over its header-serving budget; dropping", addr)
			return
		}
		logger.GetLogger().Printf("gh request: bHeight=%d, eHeight=%d, sending headers to %v", bHeight, eHeight, addr)
		SendHeaders(addr, bHeight, eHeight)
	default:
	}
}
