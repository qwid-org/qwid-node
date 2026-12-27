package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/attested"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/statistics"
)

// The network page (/api/network): figures of the last blocks of the chain this
// explorer's node follows - block times, difficulty, transactions, attestations
// and who produced what. Everything comes from the node's stored blocks; no
// node reports anything about itself (peers, latency), so "last block" of a
// delegated account is what the chain shows of it, not whether its machine is
// up.

const (
	// networkWindowBlocks is how many of the newest blocks the page covers.
	networkWindowBlocks = 100
	// networkRefreshEvery bounds how often the node is asked, whatever the
	// number of visitors: they share one answer in between.
	networkRefreshEvery = 3 * time.Second
)

// blockPoint is what the page keeps of one block.
type blockPoint struct {
	Height       int64
	Timestamp    int64
	Difficulty   int32
	TxCount      int
	Fee          int64
	Delegated    int
	Operator     common.Address
	Attestations int
	Attesters    []int // delegated accounts whose attestation the block embeds
	Proofs       int
	Bytes        int
	Supply       int64
	Price        int64
	Hash, Prev   common.Hash
}

// blockSource reads one block by height; false when the node does not give it.
type blockSource func(height int64) (blockPoint, bool)

// networkWindow holds the newest blocks, shared by every visitor. A refresh
// reads the tip (a block of the same height may have replaced it) and then only
// the heights it lacks or whose cached block the chain no longer names, at most
// readsPerRefresh blocks (S8-02: no request orders hundreds of block reads).
type networkWindow struct {
	mu              sync.Mutex
	size            int
	readsPerRefresh int
	points          map[int64]blockPoint
}

// refresh returns the window's blocks in ascending height: the unbroken run
// that ends at tip. It is shorter than size while the window is being filled
// and where the node did not give a block.
func (w *networkWindow) refresh(tip int64, fetch blockSource) []blockPoint {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.points == nil {
		w.points = map[int64]blockPoint{}
	}
	lo := tip - int64(w.size) + 1
	if lo < 0 {
		lo = 0
	}
	for h := range w.points {
		if h > tip || h < lo {
			delete(w.points, h)
		}
	}
	reads := 0
	run := []blockPoint{}
	var above blockPoint
	for h := tip; h >= lo; h-- {
		p, held := w.points[h]
		if h == tip || !held || p.Hash != above.Prev {
			if reads >= w.readsPerRefresh {
				break
			}
			reads++
			var ok bool
			if p, ok = fetch(h); !ok || (h != tip && p.Hash != above.Prev) {
				// Unreadable, or the chain moved between two reads: what was
				// read stands, the next refresh continues.
				delete(w.points, h)
				break
			}
			w.points[h] = p
		}
		run = append(run, p)
		above = p
	}
	for i, j := 0, len(run)-1; i < j; i, j = i+1, j-1 {
		run[i], run[j] = run[j], run[i]
	}
	return run
}

type networkBlock struct {
	Height       int64   `json:"height"`
	Timestamp    int64   `json:"timestamp"`
	BlockTime    int64   `json:"blockTime"` // seconds since the parent; 0 when not known
	Difficulty   int32   `json:"difficulty"`
	TxCount      int     `json:"txCount"`
	Fee          float64 `json:"fee"`
	Attestations int     `json:"attestations"`
	Proofs       int     `json:"oracleProofs"`
	Bytes        int     `json:"bytes"`
	Producer     int     `json:"producer"`
}

type networkProducer struct {
	ID          int    `json:"id"`
	Operator    string `json:"operator"`
	OperatorHex string `json:"operatorHex"`
	Blocks      int    `json:"blocks"`
	LastHeight  int64  `json:"lastHeight"`
	LastTime    int64  `json:"lastTime"`
	// From the node's validator list (RPC VALS); zero when it did not answer.
	TotalStaked   float64 `json:"totalStaked"`
	StakerCount   int     `json:"stakerCount"`
	IsOperational bool    `json:"isOperational"`
	// Node: what the account's node reports about itself, when it does.
	Node *networkNode `json:"node,omitempty"`
}

// networkAttester is one delegated account that attested blocks of the window.
type networkAttester struct {
	ID          int     `json:"id"`
	Operator    string  `json:"operator"`
	OperatorHex string  `json:"operatorHex"`
	Attested    int     `json:"attested"`
	LastHeight  int64   `json:"lastHeight"`
	LastTime    int64   `json:"lastTime"`
	TotalStaked float64 `json:"totalStaked"`
	StakerCount int     `json:"stakerCount"`
}

type networkBest struct {
	Height     int64  `json:"height"`
	Hash       string `json:"hash"`
	Timestamp  int64  `json:"timestamp"`
	Difficulty int32  `json:"difficulty"`
	TxCount    int    `json:"txCount"`
}

type networkSummary struct {
	Best            networkBest       `json:"best"`
	Blocks          []networkBlock    `json:"blocks"`
	Producers       []networkProducer `json:"producers"`
	Attesters       []networkAttester `json:"attesters"`
	AvgBlockTime    float64           `json:"avgBlockTime"`
	Tps             float64           `json:"tps"`
	Transactions    int               `json:"transactions"`
	AvgAttestations float64           `json:"avgAttestations"`
	Supply          float64           `json:"supply"`
	Price           float64           `json:"price"`

	TargetBlockTime     int64   `json:"targetBlockTime"`
	WindowBlocks        int     `json:"windowBlocks"`
	TransactionsPending int     `json:"transactionsPending"`
	Syncing             bool    `json:"syncing"`
	TotalStaked         float64 `json:"totalStaked"`
	ServerTime          int64   `json:"serverTime"`
}

// summarizeNetwork computes the page's figures from consecutive blocks in
// ascending height. A block's time is its distance to its parent; block 1's is
// left out, since block 0 carries the genesis config's date.
func summarizeNetwork(pts []blockPoint) networkSummary {
	s := networkSummary{Blocks: []networkBlock{}, Producers: []networkProducer{}, Attesters: []networkAttester{}}
	if len(pts) == 0 {
		return s
	}
	var span, spanTx int64
	intervals, attestations := 0, 0
	byID := map[int]*networkProducer{}
	attesters := map[int]*networkAttester{}
	for i, p := range pts {
		b := networkBlock{Height: p.Height, Timestamp: p.Timestamp, Difficulty: p.Difficulty, TxCount: p.TxCount,
			Fee: account.Int64toFloat64(p.Fee), Attestations: p.Attestations, Proofs: p.Proofs, Bytes: p.Bytes, Producer: p.Delegated}
		if i > 0 && pts[i-1].Height > 0 && p.Timestamp > pts[i-1].Timestamp {
			b.BlockTime = p.Timestamp - pts[i-1].Timestamp
			span += b.BlockTime
			spanTx += int64(p.TxCount)
			intervals++
		}
		s.Blocks = append(s.Blocks, b)
		s.Transactions += p.TxCount
		attestations += p.Attestations
		if p.Height == 0 {
			continue // nobody produced block 0
		}
		for _, id := range p.Attesters {
			a := attesters[id]
			if a == nil {
				a = &networkAttester{ID: id}
				attesters[id] = a
			}
			a.Attested++
			a.LastHeight, a.LastTime = p.Height, p.Timestamp
		}
		pr := byID[p.Delegated]
		if pr == nil {
			pr = &networkProducer{ID: p.Delegated}
			byID[p.Delegated] = pr
		}
		pr.Blocks++
		pr.LastHeight, pr.LastTime = p.Height, p.Timestamp
		pr.Operator, pr.OperatorHex = p.Operator.Text(), p.Operator.GetHex()
	}
	if intervals > 0 {
		s.AvgBlockTime = float64(span) / float64(intervals)
		s.Tps = float64(spanTx) / float64(span)
	}
	s.AvgAttestations = float64(attestations) / float64(len(pts))
	for _, pr := range byID {
		s.Producers = append(s.Producers, *pr)
	}
	sort.Slice(s.Producers, func(i, j int) bool {
		if s.Producers[i].Blocks != s.Producers[j].Blocks {
			return s.Producers[i].Blocks > s.Producers[j].Blocks
		}
		return s.Producers[i].ID < s.Producers[j].ID
	})
	for _, a := range attesters {
		s.Attesters = append(s.Attesters, *a)
	}
	sortAttesters(s.Attesters)
	last := pts[len(pts)-1]
	s.Best = networkBest{Height: last.Height, Hash: last.Hash.GetHex(), Timestamp: last.Timestamp, Difficulty: last.Difficulty, TxCount: last.TxCount}
	s.Supply = account.Int64toFloat64(last.Supply)
	s.Price = account.Int64toFloat64(last.Price)
	return s
}

// sortAttesters ranks by blocks attested, then stake, then account.
func sortAttesters(list []networkAttester) {
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.Attested != b.Attested {
			return a.Attested > b.Attested
		}
		if a.TotalStaked != b.TotalStaked {
			return a.TotalStaked > b.TotalStaked
		}
		return a.ID < b.ID
	})
}

// withValidators adds the stake figures of the node's validator list to the
// producers and lists the delegated accounts that produced nothing in the
// window after them, by stake.
func withValidators(s *networkSummary, vals ValidatorsResponse) {
	s.TotalStaked = vals.TotalStaked
	seen := map[int]bool{}
	byID := map[int]ValidatorInfo{}
	for _, v := range vals.Validators {
		byID[v.ID] = v
	}
	for i := range s.Producers {
		p := &s.Producers[i]
		seen[p.ID] = true
		if v, ok := byID[p.ID]; ok {
			p.TotalStaked, p.StakerCount, p.IsOperational = v.TotalStaked, v.StakerCount, v.IsOperational
		}
	}
	for i := range s.Attesters {
		a := &s.Attesters[i]
		if v, ok := byID[a.ID]; ok {
			a.TotalStaked, a.StakerCount = v.TotalStaked, v.StakerCount
			a.Operator, a.OperatorHex = textOfHex(v.OperatorAddress), v.OperatorAddress
		}
	}
	sortAttesters(s.Attesters)
	idle := []networkProducer{}
	for _, v := range vals.Validators {
		if seen[v.ID] || v.TotalStaked <= 0 {
			continue
		}
		idle = append(idle, networkProducer{ID: v.ID, Operator: textOfHex(v.OperatorAddress), OperatorHex: v.OperatorAddress,
			TotalStaked: v.TotalStaked, StakerCount: v.StakerCount, IsOperational: v.IsOperational})
	}
	sort.Slice(idle, func(i, j int) bool {
		if idle[i].TotalStaked != idle[j].TotalStaked {
			return idle[i].TotalStaked > idle[j].TotalStaked
		}
		return idle[i].ID < idle[j].ID
	})
	s.Producers = append(s.Producers, idle...)
}

// withNodes attaches the reporting nodes to their delegated accounts; one
// whose account is not in the list (no stake, no block in the window) gets a
// row of its own.
func withNodes(s *networkSummary, nodes map[int]networkNode) {
	left := map[int]networkNode{}
	for id, n := range nodes {
		left[id] = n
	}
	for i := range s.Producers {
		if n, ok := left[s.Producers[i].ID]; ok {
			n := n
			s.Producers[i].Node = &n
			delete(left, s.Producers[i].ID)
		}
	}
	ids := []int{}
	for id := range left {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	for _, id := range ids {
		n := left[id]
		s.Producers = append(s.Producers, networkProducer{ID: id, Node: &n})
	}
}

// pointOfBlock reads what the page keeps from a block and its encoded size.
func pointOfBlock(bb blocks.Block, size int) blockPoint {
	h := bb.BaseBlock.BaseHeader
	id, _ := common.GetIDFromDelegatedAccountAddress(h.DelegatedAccount)
	op := common.Address{}
	_ = op.Init(h.OperatorAccount.GetBytes())
	return blockPoint{
		Height: h.Height, Timestamp: bb.BaseBlock.BlockTimeStamp, Difficulty: h.Difficulty,
		TxCount: len(bb.TransactionsHashes), Fee: bb.BlockFee, Delegated: int(id), Operator: op,
		Attestations: len(bb.BaseBlock.Attestations), Attesters: attested.IDs(bb.BaseBlock.Attestations, h.Height), Proofs: len(bb.BaseBlock.OracleProofs), Bytes: size,
		Supply: bb.BaseBlock.Supply, Price: bb.BaseBlock.PriceOracle, Hash: bb.BlockHash, Prev: h.PreviousHash,
	}
}

func nodeBlockPoint(height int64) (blockPoint, bool) {
	reply := clientrpc.Call(SignMessage(append([]byte("DETS"), common.GetByteInt64(height)...)))
	if len(reply) < 3 || string(reply[:2]) != "BL" {
		return blockPoint{}, false
	}
	bb, err := (blocks.Block{}).GetFromBytes(reply[2:])
	if err != nil || bb.BaseBlock.BaseHeader.Height != height {
		return blockPoint{}, false
	}
	return pointOfBlock(bb, len(reply)-2), true
}

var (
	liveWindow = &networkWindow{size: networkWindowBlocks, readsPerRefresh: maxValidatorBlocks}

	networkMu      sync.Mutex
	networkAnswer  []byte
	networkBuiltAt time.Time
)

// buildNetwork asks the node; false when it gave no usable answer.
func buildNetwork() ([]byte, bool) {
	reply := clientrpc.Call(SignMessage([]byte("STAT")))
	if bytes.Equal(reply, []byte("Timeout")) {
		return nil, false
	}
	st := *statistics.GetStatsManager().Stats
	if err := common.Unmarshal(reply, common.StatDBPrefix, &st); err != nil {
		return nil, false
	}
	s := summarizeNetwork(liveWindow.refresh(st.Height, nodeBlockPoint))
	s.TransactionsPending, s.Syncing = st.TransactionsPending, st.Syncing
	s.TargetBlockTime, s.WindowBlocks = common.BlockTimeInterval, networkWindowBlocks
	s.ServerTime = time.Now().Unix()
	var vals ValidatorsResponse
	if v := clientrpc.Call(SignMessage([]byte("VALS"))); json.Unmarshal(v, &vals) == nil {
		withValidators(&s, vals)
	}
	withNodes(&s, liveBook.view())
	out, err := json.Marshal(s)
	return out, err == nil
}

// GetNetwork answers /api/network. Visitors share one answer for
// networkRefreshEvery; when the node does not answer, the last one is served.
func GetNetwork(w http.ResponseWriter, r *http.Request) {
	networkMu.Lock()
	if networkAnswer == nil || time.Since(networkBuiltAt) >= networkRefreshEvery {
		if out, ok := buildNetwork(); ok {
			networkAnswer = out
		}
		networkBuiltAt = time.Now()
	}
	out := networkAnswer
	networkMu.Unlock()
	if out == nil {
		jsonError(w, "Timeout", http.StatusGatewayTimeout)
		return
	}
	_, _ = w.Write(out)
}
