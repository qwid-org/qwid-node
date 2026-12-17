package handlers

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/nodereport"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/wallet"
)

// Node reports (docs/explorer-node-reports.md): a node whose operator set
// STATS_URL tells this explorer its own figures. A report is shown only when
// it is signed by a registered key of the operator of the delegated account it
// names; everything else in it is that operator's word. Reports live in memory
// only, and the address a report came from is used for one city lookup and
// then dropped.

const (
	reportClockSkew = 60 * time.Second // a report's send time against our clock
	reportMinGap    = 3 * time.Second  // between two accepted reports of one account
	reportOnlineFor = 30 * time.Second // a node is "online" this long after a report
	reportKeptFor   = 10 * time.Minute // then it leaves the page
	reportTrustFor  = time.Minute      // how long a chain lookup is remembered
	reportNoneFor   = 10 * time.Second // ... when it found no operator
	// tipClockSlack: how far before its block's own second a node may say it
	// applied it (clocks differ) and still be counted for propagation.
	tipClockSlack    = 2 * time.Second
	reportTipsKept   = 512              // block hashes whose first sighting is remembered
	validatorsShared = 10 * time.Second // one VALS reply serves the lookups of this long
)

type nodeLocation struct {
	City, Country string
	Lat, Lon      float64
	OK            bool
}

type nodeRecord struct {
	report nodereport.Report
	at     time.Time
	loc    nodeLocation
	// timed: the report's "applied at" is of a block this explorer's node
	// holds and not before that block existed, so it counts for propagation.
	timed bool
}

// registeredKey is one key in force of an operator.
type registeredKey struct {
	id      common.Address
	scheme  string
	primary bool
}

// accountKeys is what the chain says about a delegated account: its operator
// (40 lowercase hex digits, "" for none) and that operator's keys in force.
type accountKeys struct {
	operator string
	keys     []registeredKey
	until    time.Time
}

// networkNode is what the network page shows of a reporting node.
type networkNode struct {
	Name          string  `json:"name"`
	Online        bool    `json:"online"`
	AgeSec        int64   `json:"ageSec"`
	Height        int64   `json:"height"`
	Peers         int     `json:"peers"`
	LatencyMs     int64   `json:"latencyMs"`     // -1: not known
	PropagationMs int64   `json:"propagationMs"` // -1: not known
	Version       string  `json:"version"`
	Syncing       bool    `json:"syncing"`
	Pending       int     `json:"pending"`
	UptimeSec     int64   `json:"uptimeSec"`
	Located       bool    `json:"located"`
	City          string  `json:"city,omitempty"`
	Country       string  `json:"country,omitempty"`
	Lat           float64 `json:"lat"`
	Lon           float64 `json:"lon"`
}

type reportBook struct {
	mu    sync.Mutex
	nodes map[int]*nodeRecord
	// chain: the chain lookups, remembered per account - whatever keys a
	// sender tries, one account costs the node one lookup per reportTrustFor.
	chain map[int]accountKeys
	// firstApplied: per block hash, the earliest time a node said it applied
	// it; tipOrder bounds the map.
	firstApplied map[string]int64
	tipOrder     []string

	now func() time.Time
	// operatorOf: the operator (40 hex digits) of a delegated account, "" when
	// it has none; an error when the node gave no answer.
	operatorOf func(account int) (string, error)
	// keysOf: the operator's keys in force.
	keysOf func(operator string) ([]registeredKey, error)
	// blockTime: the timestamp (seconds) of the block with that hash at that
	// height, when this explorer's node holds it. Asked only for a report
	// whose signature verified.
	blockTime func(hash string, height int64) (int64, bool)
	verify    func(msg, sig, pub []byte, primary bool) bool
	locate    func(ip string) nodeLocation
}

func (b *reportBook) pruneLocked(now time.Time) {
	for id, n := range b.nodes {
		if now.Sub(n.at) >= reportKeptFor {
			delete(b.nodes, id)
		}
	}
}

// accept judges one report from sourceIP: the HTTP status and, for a refusal,
// why. Nothing is kept of a refused report.
func (b *reportBook) accept(env []byte, sourceIP string) (int, string) {
	r, msg, sig, err := nodereport.Open(env)
	if err != nil {
		return http.StatusBadRequest, err.Error()
	}
	if err := r.ShapeRefusal(); err != nil {
		return http.StatusBadRequest, err.Error()
	}
	now := b.now()
	if d := now.Sub(time.UnixMilli(r.SentMs)); d > reportClockSkew || d < -reportClockSkew {
		return http.StatusBadRequest, "the report's time is more than a minute from this explorer's clock - check the node's clock"
	}
	keyID, err := common.KeyID(r.Scheme, r.PubKey)
	if err != nil {
		return http.StatusBadRequest, "the public key is not of the named scheme"
	}

	b.mu.Lock()
	if b.nodes == nil {
		b.nodes, b.chain, b.firstApplied = map[int]*nodeRecord{}, map[int]accountKeys{}, map[string]int64{}
	}
	if last, ok := b.nodes[r.Account]; ok {
		if r.SentMs <= last.report.SentMs {
			b.mu.Unlock()
			return http.StatusConflict, "a report at least as new was already taken"
		}
		if now.Sub(last.at) < reportMinGap {
			b.mu.Unlock()
			return http.StatusTooManyRequests, "reports of one account are taken every few seconds"
		}
	}
	known, remembered := b.chain[r.Account]
	b.mu.Unlock()

	if !remembered || !now.Before(known.until) {
		operator, err := b.operatorOf(r.Account)
		if err != nil {
			return http.StatusServiceUnavailable, "this explorer's node did not answer - try again"
		}
		known = accountKeys{operator: operator, until: now.Add(reportNoneFor)}
		if operator != "" {
			if known.keys, err = b.keysOf(operator); err != nil {
				return http.StatusServiceUnavailable, "this explorer's node did not answer - try again"
			}
			known.until = now.Add(reportTrustFor)
		}
		b.mu.Lock()
		b.chain[r.Account] = known
		b.mu.Unlock()
	}
	if known.operator == "" || known.operator != strings.ToLower(r.Operator) {
		return http.StatusForbidden, "the chain names another operator for this delegated account"
	}
	primary, registered := false, false
	for _, k := range known.keys {
		if k.id == keyID && k.scheme == r.Scheme {
			primary, registered = k.primary, true
		}
	}
	if !registered {
		return http.StatusForbidden, "the key is not a registered key of the account's operator"
	}
	if !b.verify(msg, sig, r.PubKey, primary) {
		return http.StatusForbidden, "the signature does not verify under the operator's key"
	}
	loc := b.locate(sourceIP)
	// The applied time counts for propagation only when it can be true: of a
	// block this explorer's node holds, not before that block's own second
	// and not after now. Anything else is shown for nobody.
	timed := false
	if ts, held := b.blockTime(r.TipHash, r.Height); held && r.TipAppliedMs > 0 {
		timed = r.TipAppliedMs >= ts*1000-tipClockSlack.Milliseconds() && r.TipAppliedMs <= now.Add(reportClockSkew).UnixMilli()
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if last, ok := b.nodes[r.Account]; ok && r.SentMs <= last.report.SentMs {
		return http.StatusConflict, "a report at least as new was already taken"
	}
	b.nodes[r.Account] = &nodeRecord{report: r, at: now, loc: loc, timed: timed}
	if timed {
		first, seen := b.firstApplied[r.TipHash]
		if !seen {
			b.tipOrder = append(b.tipOrder, r.TipHash)
			if len(b.tipOrder) > reportTipsKept {
				delete(b.firstApplied, b.tipOrder[0])
				b.tipOrder = b.tipOrder[1:]
			}
		}
		if !seen || r.TipAppliedMs < first {
			b.firstApplied[r.TipHash] = r.TipAppliedMs
		}
	}
	b.pruneLocked(now)
	return http.StatusOK, ""
}

// view is the reporting nodes by delegated account.
func (b *reportBook) view() map[int]networkNode {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	b.pruneLocked(now)
	out := map[int]networkNode{}
	for id, n := range b.nodes {
		r := n.report
		age := now.Sub(n.at)
		peers := r.PeersSync
		if r.PeersNonce > peers {
			peers = r.PeersNonce
		}
		if r.PeersTx > peers {
			peers = r.PeersTx
		}
		v := networkNode{Name: r.Name, Online: age < reportOnlineFor, AgeSec: int64(age / time.Second), Height: r.Height,
			Peers: peers, LatencyMs: r.LatencyMs, PropagationMs: -1, Version: r.Version, Syncing: r.Syncing,
			Pending: r.Pending, UptimeSec: r.UptimeSec}
		if first, ok := b.firstApplied[r.TipHash]; ok && n.timed && r.TipAppliedMs >= first {
			v.PropagationMs = r.TipAppliedMs - first
		}
		if n.loc.OK {
			// City level, never closer.
			v.Located, v.City, v.Country = true, n.loc.City, n.loc.Country
			v.Lat, v.Lon = math.Round(n.loc.Lat*10)/10, math.Round(n.loc.Lon*10)/10
		}
		out[id] = v
	}
	return out
}

// liveVerify is the explorer's signature rule for a report: the signature's
// slot flag must be the key's slot, and it must verify under the schemes in
// force - a paused scheme signs nothing.
func liveVerify(msg, sig, pub []byte, primary bool) bool {
	if flag, ok := common.SignatureFlag(sig); !ok || flag != primary {
		return false
	}
	return wallet.Verify(msg, sig, pub, common.SigName(), common.SigName2(), common.IsPaused(), common.IsPaused2())
}

var (
	valsMu         sync.Mutex
	valsAnswer     ValidatorsResponse
	valsAt         time.Time
	valsKnown      bool
	valsRefreshing bool
)

// liveOperatorOf asks the node's validator list, shared for a few seconds.
// One caller refreshes it; the others use the list they have meanwhile, so a
// slow node does not queue every report behind one call.
func liveOperatorOf(account int) (string, error) {
	valsMu.Lock()
	if time.Since(valsAt) >= validatorsShared && !valsRefreshing {
		valsRefreshing = true
		valsMu.Unlock()
		reply := clientrpc.Call(SignMessage([]byte("VALS")))
		var v ValidatorsResponse
		ok := !bytes.Equal(reply, []byte("Timeout")) && json.Unmarshal(reply, &v) == nil
		valsMu.Lock()
		valsRefreshing = false
		if ok {
			valsAnswer, valsAt, valsKnown = v, time.Now(), true
		}
	}
	list, have := valsAnswer, valsKnown
	valsMu.Unlock()
	if !have {
		return "", errors.New("no validator list")
	}
	for _, v := range list.Validators {
		if v.ID == account {
			op := strings.ToLower(v.OperatorAddress)
			if strings.Trim(op, "0") == "" {
				return "", nil
			}
			return op, nil
		}
	}
	return "", nil
}

// liveKeysOf asks the node which keys the operator has in force (RPC PUBA).
func liveKeysOf(operator string) ([]registeredKey, error) {
	addr, err := hex.DecodeString(operator)
	if err != nil || len(addr) != common.AddressLength {
		return nil, nil
	}
	reply := clientrpc.Call(SignMessage(append([]byte("PUBA"), addr...)))
	var resp struct {
		Error     string `json:"error"`
		Addresses []struct {
			Address string `json:"address"`
			Primary bool   `json:"primary"`
			Scheme  string `json:"scheme"`
		} `json:"addresses"`
	}
	if bytes.Equal(reply, []byte("Timeout")) || json.Unmarshal(reply, &resp) != nil || resp.Error != "" {
		return nil, errors.New("no key list")
	}
	keys := []registeredKey{}
	for _, a := range resp.Addresses {
		raw, err := hex.DecodeString(a.Address)
		id := common.Address{}
		if err != nil || id.Init(raw) != nil {
			continue
		}
		keys = append(keys, registeredKey{id: id, scheme: a.Scheme, primary: a.Primary})
	}
	return keys, nil
}

// liveBlockTime answers from the Network page's window of newest blocks and,
// for a block not in it (nobody has the page open, or the node is ahead of
// the last refresh), from the node's block at that height.
func liveBlockTime(hash string, height int64) (int64, bool) {
	liveWindow.mu.Lock()
	p, held := liveWindow.points[height]
	liveWindow.mu.Unlock()
	if !held || p.Hash.GetHex() != hash {
		if p, held = nodeBlockPoint(height); !held || p.Hash.GetHex() != hash {
			return 0, false
		}
	}
	return p.Timestamp, true
}

var liveBook = &reportBook{
	now:        time.Now,
	operatorOf: liveOperatorOf,
	keysOf:     liveKeysOf,
	blockTime:  liveBlockTime,
	verify:     liveVerify,
	locate:     func(string) nodeLocation { return nodeLocation{} },
}

// ClientIP reads the address a request came from; cmd/explorer sets it to the
// rule its rate limiter uses (TRUST_PROXY included).
var ClientIP = func(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// PostNodeReport answers POST /api/node-report.
func PostNodeReport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonError(w, "send a node report with POST", http.StatusMethodNotAllowed)
		return
	}
	env, err := io.ReadAll(http.MaxBytesReader(w, r.Body, nodereport.MaxEnvelopeBytes+1))
	if err != nil || len(env) > nodereport.MaxEnvelopeBytes {
		jsonError(w, "report too large", http.StatusRequestEntityTooLarge)
		return
	}
	// A report is signed for one network: without ours nothing verifies.
	if err := clientrpc.EnsureChainTag(); err != nil {
		jsonError(w, "this explorer does not know its network yet - try again", http.StatusServiceUnavailable)
		return
	}
	if code, why := liveBook.accept(env, ClientIP(r)); code != http.StatusOK {
		jsonError(w, why, code)
		return
	}
	jsonResponse(w, map[string]bool{"ok": true})
}
