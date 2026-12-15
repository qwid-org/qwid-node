package tcpip

import (
	"bytes"
	"fmt"
	"net"
	"sync"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

var bannedIP map[[4]byte]int64
var bannedIPMutex sync.RWMutex
var whiteListIPs map[[4]byte]bool
var blackListIPs map[[4]byte]bool

func init() {
	bannedIP = map[[4]byte]int64{}
	whiteListIPs = map[[4]byte]bool{}
	blackListIPs = map[[4]byte]bool{}
}

// NP-C1: whiteListIPs is guarded by bannedIPMutex (the same lock as bannedIP),
// since the two are always consulted together.
func AddWhiteListIPs(ip [4]byte) {
	bannedIPMutex.Lock()
	defer bannedIPMutex.Unlock()
	whiteListIPs[ip] = true
}

// AddBlackListIPs permanently bans ip (configured via BLACKLIST_IP in .env).
// A blacklisted IP is rejected on inbound accept, outbound dial and peer
// discovery, never expires, and takes precedence over the whitelist.
func AddBlackListIPs(ip [4]byte) {
	bannedIPMutex.Lock()
	defer bannedIPMutex.Unlock()
	blackListIPs[ip] = true
}

// isWhitelisted reports whether ip is whitelisted, taking the read lock.
func isWhitelisted(ip [4]byte) bool {
	bannedIPMutex.RLock()
	defer bannedIPMutex.RUnlock()
	return whiteListIPs[ip]
}

// Ban escalation (NETWORK-06). A repeated ban of one source lasts twice the
// previous one, from BannedTimeSeconds (60 s) up to MaxBannedTimeSeconds
// (1 h); every ban-free hour since the last ban ENDED halves the next one
// (one level down). The level is kept in banHistory, at most maxBanHistory
// IPs; when it is full, the record whose ban ended longest ago leaves. That
// record is the most decayed one, and dropping it lifts no ban (the running
// bans are in bannedIP): an attacker cycling addresses can at most make us
// forget the history of a source whose ban ended before all of its own did.
// A BanIP while a ban of the source is still running neither extends nor
// escalates it (ruling R9); it only severs the connections again. An
// operator-chosen source (IsOperatorChosenSource: WHITELIST_IP, a CLI peer, a
// peer we hold an outbound connection to) keeps the flat BannedTimeSeconds
// and gets no record - on a small network a doubled ban of the only sync
// peer would stall the node; WHITELIST_IP is never banned at all. The
// connection-rate ban (banForConnectionRate, ruling R24) is flat too and
// leaves the history alone.
const (
	// maxBanHistory bounds banHistory.
	maxBanHistory = 4096
	// maxBanLevel: BannedTimeSeconds << 6 = 3840 s is past the 1 h cap.
	maxBanLevel = 6
	// banDecaySeconds: one level down per ban-free hour.
	banDecaySeconds int64 = 3600
)

// banRecord is a source's escalation state: the level of its next ban and
// when its last ban ended (unix seconds).
type banRecord struct {
	level int
	last  int64
}

// banHistory is guarded by bannedIPMutex.
var banHistory = map[[4]byte]banRecord{}

// banNow is the ban clock (unix seconds); a variable for tests.
var banNow = common.GetCurrentTimeStampInSecond

// banDurationLocked returns the length of a new ban of ip at now and records
// it. Caller holds bannedIPMutex.
func banDurationLocked(ip [4]byte, now int64, operatorChosen bool) int64 {
	if operatorChosen {
		return common.BannedTimeSeconds
	}
	rec, ok := banHistory[ip]
	if ok && now > rec.last {
		rec.level -= int((now - rec.last) / banDecaySeconds)
		rec.level = max(rec.level, 0)
	}
	d := min(common.BannedTimeSeconds<<rec.level, common.MaxBannedTimeSeconds)
	rec.level = min(rec.level+1, maxBanLevel)
	rec.last = now + d
	if !ok && len(banHistory) >= maxBanHistory {
		var oldest [4]byte
		first := true
		for k, r := range banHistory {
			if first || r.last < banHistory[oldest].last {
				oldest, first = k, false
			}
		}
		delete(banHistory, oldest)
	}
	banHistory[ip] = rec
	return d
}

func IsIPBanned(ip [4]byte) bool {
	ip = canonicalIP(ip) // bans are per transport source, tags may be handles
	bannedIPMutex.Lock()
	defer bannedIPMutex.Unlock()
	if blackListIPs[ip] {
		return true
	}
	if whiteListIPs[ip] {
		return false
	}
	if hbanned, ok := bannedIP[ip]; ok {
		if hbanned > banNow() {
			return true
		}
		delete(bannedIP, ip) // NP-M1: evict the expired ban so the map does not grow unboundedly
	}
	return false
}

func BanIP(ip [4]byte) {
	banIP(ip, false)
}

// banForConnectionRate is the connection-rate ban (ruling R24, final review
// I-4): the flat BannedTimeSeconds, the escalation history untouched. Two
// honest nodes behind one address re-dialling three topics exceed the rate
// limit; an escalating ban would lock them out for up to an hour.
func banForConnectionRate(ip [4]byte) {
	banIP(ip, true)
}

// banIP bans ip; flat bans last BannedTimeSeconds and neither read nor
// advance the escalation history.
func banIP(ip [4]byte, flat bool) {
	ip = canonicalIP(ip) // bans are per transport source, tags may be handles
	// internal IP should not be banned || bytes.Equal(ip[:2], InternalIP[:2])
	if isWhitelisted(ip) {
		return
	}
	// Before bannedIPMutex: IsOperatorChosenSource reads PeersMutex.
	operatorChosen := IsOperatorChosenSource(NonceTopic, ip) ||
		IsOperatorChosenSource(TransactionTopic, ip) ||
		IsOperatorChosenSource(SyncTopic, ip)
	bannedIPMutex.Lock()
	// NP-M1: opportunistically evict already-expired bans so the map self-trims
	// even for IPs that are never re-checked.
	nowTs := banNow()
	for k, exp := range bannedIP {
		if exp <= nowTs {
			delete(bannedIP, k)
		}
	}
	if _, running := bannedIP[ip]; running {
		// R9: a ban in force is neither extended nor escalated.
		logger.GetLogger().Println("BANNING (ban already in force)", ip)
	} else {
		d := common.BannedTimeSeconds
		if !flat {
			d = banDurationLocked(ip, nowTs, operatorChosen)
		}
		logger.GetLogger().Printf("BANNING %v for %d s", ip, d)
		bannedIP[ip] = nowTs + d
	}
	bannedIPMutex.Unlock()
	pruneRateLimits(ip)
	// Lock, not TryLock: every caller releases PeersMutex before banning, and
	// a TryLock that lost a race silently left the banned peer connected.
	PeersMutex.Lock()
	defer PeersMutex.Unlock()
	if _, ok := validPeersConnected[ip]; ok {
		delete(validPeersConnected, ip)
	}
	if _, ok := nodePeersConnected[ip]; ok {
		delete(nodePeersConnected, ip)
	}
	// Connection maps are keyed by peer handle where one exists, so match
	// every key whose transport address is the banned IP - a ban is per
	// source and must sever ALL nodes arriving from it. Not the self-nonce
	// topic (ruling R20): every connection there is provably this node's own
	// (NETWORK-04), and behind a hairpin NAT it is keyed by the router's
	// address, which a host behind our NAT can get banned - cutting it would
	// take away the node's production trigger.
	for _, topic := range [][2]byte{NonceTopic, TransactionTopic, SyncTopic} {
		for key, tcpConn := range tcpConnections[topic] {
			if canonicalIP(key) == ip {
				CloseAndRemoveConnection(tcpConn)
			}
		}
		// Audit 2026-12-15 S2: also the streams that are no send path - one
		// we dialled while the accepted link held the slot, or the reverse.
		// Their receive loops kept reading the banned source, and a dialled
		// one re-dialled it in place.
		for _, m := range []map[[2]byte]map[[4]byte]net.Conn{outboundConns, acceptedConnections} {
			for key, c := range m[topic] {
				if canonicalIP(key) != ip {
					continue
				}
				delete(m[topic], key)
				if c != nil {
					c.Close()
					stopSender(c)
				}
			}
		}
	}
}

func ReduceAndCheckIfBanIP(ip [4]byte) {
	ip = canonicalIP(ip) // trust/bans are per transport source, tags may be handles
	PeersMutex.Lock()
	ban := false
	if _, ok := validPeersConnected[ip]; ok {
		ban = ReduceTrustRegisterPeer(ip)
	}
	_, trusted := validPeersConnected[ip]
	PeersMutex.Unlock()
	if ban || !trusted {
		logger.GetLogger().Println("not trusted ip", ip)
		// Outside PeersMutex (S1-05): BanIP severs the peer's connections under
		// PeersMutex itself, and called with the lock held its TryLock always
		// failed - the ban was recorded but the peer stayed connected.
		BanIP(ip)
	}
}

// GetConnectedPeersInfo returns info about all connected peers
func GetConnectedPeersInfo() []map[string]interface{} {
	PeersMutex.RLock()
	defer PeersMutex.RUnlock()

	peers := []map[string]interface{}{}
	seen := map[[4]byte]bool{}

	for ip, trust := range nodePeersConnected {
		if bytes.Equal(ip[:], MyIP[:]) {
			continue
		}
		if seen[ip] {
			continue
		}
		seen[ip] = true

		validTrust := 0
		if t, ok := validPeersConnected[ip]; ok {
			validTrust = t
		}

		// Check which topics this peer is connected on
		topics := []string{}
		for topic, conns := range tcpConnections {
			if _, ok := conns[ip]; ok {
				switch topic {
				case TransactionTopic:
					topics = append(topics, "transactions")
				case NonceTopic:
					topics = append(topics, "nonce")
				case SelfNonceTopic:
					topics = append(topics, "self-nonce")
				case SyncTopic:
					topics = append(topics, "sync")
				}
			}
		}

		peers = append(peers, map[string]interface{}{
			"ip":         formatIP(ip),
			"trustLevel": trust,
			"validTrust": validTrust,
			"isNodePeer": trust > 1,
			"topics":     topics,
		})
	}

	return peers
}

// GetBannedPeersInfo returns info about all banned peers
func GetBannedPeersInfo() []map[string]interface{} {
	bannedIPMutex.RLock()
	defer bannedIPMutex.RUnlock()

	now := common.GetCurrentTimeStampInSecond()
	banned := []map[string]interface{}{}

	for ip, expiration := range bannedIP {
		if expiration > now {
			banned = append(banned, map[string]interface{}{
				"ip":            formatIP(ip),
				"banExpiration": expiration,
				"remainingTime": expiration - now,
			})
		}
	}

	return banned
}

// GetWhitelistedIPs returns list of whitelisted IPs
func GetWhitelistedIPs() []string {
	bannedIPMutex.RLock()
	defer bannedIPMutex.RUnlock()
	ips := []string{}
	for ip := range whiteListIPs {
		ips = append(ips, formatIP(ip))
	}
	return ips
}

func formatIP(ip [4]byte) string {
	return fmt.Sprintf("%d.%d.%d.%d", ip[0], ip[1], ip[2], ip[3])
}

// MaxMessageSizeForTopic returns the per-topic inbound message-size cap in bytes,
// replacing the single global MaxMessageSizeBytes at the receive-loop check.
// Unknown topics get the tightest cap. Shrinks the buffering DoS surface for
// Nonce/SelfNonce/Sync/RPC. TransactionTopic keeps the full global cap because
// tx-gossip (up to MaxTransactionsPerBlock txs) and sync "bx" recovery (up to
// MaxNumberTransactionInChunk txs) are sent as un-chunked batches — a tighter
// cap would reject legitimate batches and get honest peers banned.
func MaxMessageSizeForTopic(topic [2]byte) int32 {
	switch topic {
	case NonceTopic, SelfNonceTopic:
		// Block broadcasts travel on this topic, not just nonces — see
		// MaxMsgSizeNonce.
		return common.MaxMsgSizeNonce
	case TransactionTopic:
		// Senders cut transaction batches to MaxTxMessageBytes.
		return common.MaxMsgSizeTx
	case SyncTopic:
		return common.MaxMsgSizeSync
	case RPCTopic:
		return common.MaxMsgSizeRPC
	default:
		return common.MaxMsgSizeSmall
	}
}

type rateWindow struct {
	windowStart int64 // unix seconds
	count       int
	penalised   bool // an excess in this window has already cost trust
}

// msgRateKey buckets a peer's message budget by IP *and* traffic class, so one
// class cannot consume another's allowance. See AllowMessageFromIPForHead.
type msgRateKey struct {
	ip    [4]byte
	class uint8
}

const (
	// msgClassGossip is best-effort traffic: transaction and block propagation.
	// Losing a message here costs nothing — it will be re-gossiped.
	msgClassGossip uint8 = 0
	// msgClassSync is the request/answer traffic sync depends on. A dropped
	// message here is NOT re-sent by the protocol on its own: the node waits for
	// an answer that will never come, and the stall watchdog eventually rewinds
	// the chain.
	msgClassSync uint8 = 1
)

// syncCriticalHeads are the message heads that carry sync forward: height
// exchange, header request/answer, and the missing-transaction request/answer.
var syncCriticalHeads = map[[2]byte]bool{
	{'h', 'i'}: true, // height advertisement
	{'g', 'h'}: true, // get headers
	{'s', 'h'}: true, // send headers
	{'b', 't'}: true, // request transactions of a block being synced
	{'b', 'x'}: true, // the answer to bt
	{'s', 't'}: true, // sync transactions
}

var (
	msgRate       = map[msgRateKey]*rateWindow{}
	msgRateMutex  sync.Mutex
	connRate      = map[[4]byte]*rateWindow{}
	connRateMutex sync.Mutex
)

// maxRateEntries bounds msgRate and connRate (AUD5-3B-10, design section 5
// item 6): before a NEW key goes in while a table holds this many, the
// windows that have passed leave, then - if it is still full - the entry
// with the oldest window (boundRateMapLocked).
const maxRateEntries = 4096

// boundRateMapLocked makes room for a NEW key in m (AUD5-3B-10), called with
// the table's mutex held before the insertion. Below maxRateEntries it does
// nothing, so a table that never fills behaves exactly as before. At the
// bound every window that has passed (now - windowStart >= windowSecs)
// leaves - its next event would reset it anyway, so nothing changes for its
// source - and, if the table is still full, the entry with the oldest window
// leaves: its source starts a fresh window at its next event.
//
// Known limit (ruling R17): evicting a LIVE window forgets an under-limit
// count, so a source can exceed its per-window limit - only when more than
// maxRateEntries distinct sources are inside their windows at once. A source
// over the connection limit is banned through bannedIP (banForConnectionRate,
// which also prunes its entry) and one over the message limit is charged in
// the violation ledger (ReduceTrustRegisterPeer), both independent of this
// table. O(len(m)) per insertion only while the table is full. No I/O.
func boundRateMapLocked[K comparable](m map[K]*rateWindow, now, windowSecs int64) {
	if len(m) < maxRateEntries {
		return
	}
	for k, w := range m {
		if now-w.windowStart >= windowSecs {
			delete(m, k)
		}
	}
	if len(m) < maxRateEntries {
		return
	}
	var oldestKey K
	var oldest *rateWindow
	for k, w := range m {
		if oldest == nil || w.windowStart < oldest.windowStart {
			oldestKey, oldest = k, w
		}
	}
	delete(m, oldestKey)
}

// allowInWindow records one event at `now` and reports whether the running count
// stays within `limit` over a `windowSecs` sliding window (reset when the window
// elapses). Pure/deterministic given its inputs.
func allowInWindow(w *rateWindow, now int64, limit int, windowSecs int64) bool {
	if now-w.windowStart >= windowSecs {
		w.windowStart = now
		w.count = 0
		w.penalised = false
	}
	w.count++
	return w.count <= limit
}

// AllowMessageFromIP reports whether ip may send another message now, throttling
// at MessageRateLimit per MessageRateWindowSeconds. Whitelisted IPs always pass
// and are not counted. It charges the gossip budget; use
// AllowMessageFromIPForHead when the message head is known.
func AllowMessageFromIP(ip [4]byte) bool {
	return AllowMessageFromIPForHead(ip, [2]byte{})
}

// AllowMessageFromIPForHead is AllowMessageFromIP with the message head taken
// into account, so sync traffic and gossip are throttled against SEPARATE
// budgets of MessageRateLimit per MessageRateWindowSeconds each.
//
// The single shared budget was a sync deadlock waiting to happen. A peer far
// ahead of us gossips its whole transaction pool; if this node cannot decode or
// accept those transactions, they never enter its pool, so the peer re-gossips
// them every round, indefinitely. That flood alone exceeds the per-IP budget —
// which is keyed by IP, not by connection, so it drains the allowance for EVERY
// topic from that peer — and the "bx" answer carrying the one transaction the
// node needs to apply the next block is dropped along with it. The node then
// waits, the stall watchdog rewinds, and the chain walks backwards while the
// link looks healthy.
//
// Splitting the budgets keeps the flood protection (a flooder is still throttled
// in its own class) while guaranteeing that best-effort traffic cannot starve
// the path sync actually depends on.
func AllowMessageFromIPForHead(ip [4]byte, head [2]byte) bool {
	allowed, _ := CheckMessageRate(ip, head)
	return allowed
}

// CheckMessageRate is AllowMessageFromIPForHead that also says whether a
// refused message should cost the sender trust: only the first excess in a
// window does. Every message over the limit used to count as a violation, so
// a single burst - the TCP backlog a peer's 'hi' broadcasts pile into while a
// link is down, delivered at once when it comes back - banned honest peers
// (audit F3-05). Excess messages are still dropped; a sustained flood still
// earns a violation per window, faster than violations are forgiven.
func CheckMessageRate(ip [4]byte, head [2]byte) (allowed, penalise bool) {
	ip = canonicalIP(ip) // rate limits are per transport source, tags may be handles
	if isWhitelisted(ip) {
		return true, false
	}
	class := msgClassGossip
	if syncCriticalHeads[head] {
		class = msgClassSync
	}
	key := msgRateKey{ip: ip, class: class}
	now := common.GetCurrentTimeStampInSecond()
	msgRateMutex.Lock()
	defer msgRateMutex.Unlock()
	w, ok := msgRate[key]
	if !ok {
		boundRateMapLocked(msgRate, now, common.MessageRateWindowSeconds)
		w = &rateWindow{windowStart: now}
		msgRate[key] = w
	}
	if allowInWindow(w, now, common.MessageRateLimit, common.MessageRateWindowSeconds) {
		return true, false
	}
	penalise = !w.penalised
	w.penalised = true
	return false, penalise
}

// AllowConnectionFromIP reports whether ip may make another connection attempt
// now, throttling at ConnectionRateLimit per ConnectionRateWindowSeconds.
// Whitelisted IPs always pass.
func AllowConnectionFromIP(ip [4]byte) bool {
	if isWhitelisted(ip) {
		return true
	}
	now := common.GetCurrentTimeStampInSecond()
	connRateMutex.Lock()
	defer connRateMutex.Unlock()
	w, ok := connRate[ip]
	if !ok {
		boundRateMapLocked(connRate, now, common.ConnectionRateWindowSeconds)
		w = &rateWindow{windowStart: now}
		connRate[ip] = w
	}
	return allowInWindow(w, now, common.ConnectionRateLimit, common.ConnectionRateWindowSeconds)
}

// pruneRateLimits drops an IP's rate/reconnection state — called when it is banned,
// to bound long-run map growth.
func pruneRateLimits(ip [4]byte) {
	msgRateMutex.Lock()
	for _, class := range []uint8{msgClassGossip, msgClassSync} {
		delete(msgRate, msgRateKey{ip: ip, class: class})
	}
	msgRateMutex.Unlock()
	connRateMutex.Lock()
	delete(connRate, ip)
	connRateMutex.Unlock()
}
