package recoveryplan

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/wallet"
)

// The bind epoch (KEYS-12, CLAUDE.md "Recovery commitment"): a commitment
// reveal applies only with a bind included in the first
// common.RecoveryBindWindowBlocks blocks of its commitment's epoch, which the
// first bind for the commitment in force starts. A wallet decides from the
// node's RBND answer whether a bind can still count before it sends one, and
// never sends a reveal whose bind cannot - it would publish the secret for
// nothing. An address opening's bind has no window.

// BindState is the node's RBND answer for one bind key and identity.
type BindState struct {
	Exists      bool   `json:"exists"`
	Height      int64  `json:"height"`
	ReadyAt     int64  `json:"readyAt"`
	ExpiresAt   int64  `json:"expiresAt"`
	Identity    string `json:"identity"`
	Commit      string `json:"commit"`
	PendingAt   int64  `json:"pendingAt"`
	EpochCommit string `json:"epochCommit"`
	EpochStart  int64  `json:"epochStart"`
	WindowEnd   int64  `json:"windowEnd"`
	NextEpochAt int64  `json:"nextEpochAt"`
	InWindow    bool   `json:"inWindow"`
}

// ReadBind asks RBND about the bind stored under key for identity. An answer
// that does not name the identity comes from a node that cannot tell the bind
// window: it is an error, and nothing is sent on it.
func ReadBind(call func(string, []byte) []byte, key [32]byte, identity common.Address) (BindState, error) {
	var st BindState
	if err := json.Unmarshal(call("RBND", append(key[:], identity.GetBytes()...)), &st); err != nil {
		return st, fmt.Errorf("the node gave no readable recovery bind record: %w", err)
	}
	if st.Identity != hex.EncodeToString(identity.GetBytes()) {
		return st, errors.New("the node does not report the bind window of this identity - upgrade it")
	}
	return st, nil
}

// Verdict is what a bind can still do.
type Verdict int

const (
	// BindSend: no bind of this payload is on chain, and one included now counts.
	BindSend Verdict = iota
	// BindHold: the window of the commitment's epoch has closed; a bind
	// counts again only from NextEpochAt, when a new epoch can start.
	BindHold
	// BindCounts: on chain inside its epoch's window - its reveal can apply.
	BindCounts
	// BindBurned: on chain outside the window - its reveal never applies, and
	// a bind of the same payload again keeps this one's height.
	BindBurned
	// BindNotInForce: the bind is for a commitment that is not in force, or
	// that a pending one replaces before a reveal could apply.
	BindNotInForce
)

var verdictNames = map[Verdict]string{BindSend: "send", BindHold: "hold", BindCounts: "counts", BindBurned: "burned", BindNotInForce: "notInForce"}

func (v Verdict) String() string { return verdictNames[v] }

// Verdict judges a bind for commitment c - zero for an address opening - at
// block next.
func (st BindState) Verdict(c common.Address, next int64) Verdict {
	if st.Exists && next > st.ExpiresAt {
		// Expired, pruned only at the end of the next block: no bind (review L3).
		st.Exists, st.InWindow = false, false
	}
	if c == (common.Address{}) {
		if st.Exists {
			return BindCounts
		}
		return BindSend
	}
	revealAt := next + common.RecoveryBindDelayBlocks
	if st.Exists {
		revealAt = max(next, st.ReadyAt)
	}
	ofC := st.EpochCommit == hex.EncodeToString(c.GetBytes())
	switch {
	case st.Commit != hex.EncodeToString(c.GetBytes()) || (st.PendingAt != 0 && st.PendingAt <= revealAt):
		return BindNotInForce
	case st.Exists && ofC && st.InWindow:
		return BindCounts
	case st.Exists:
		return BindBurned
	case ofC && next >= st.WindowEnd && next < st.NextEpochAt:
		return BindHold
	}
	return BindSend
}

// Describe says, in the tools' words, what verdict v means for the owner.
func (st BindState) Describe(v Verdict, c common.Address, next int64) string {
	switch v {
	case BindCounts:
		if c == (common.Address{}) {
			return fmt.Sprintf("the bind is on chain since block %d: the reveal is possible from block %d", st.Height, st.ReadyAt)
		}
		return fmt.Sprintf("the bind is on chain since block %d, inside its bind window: the reveal is possible from block %d", st.Height, st.ReadyAt)
	case BindBurned:
		// A bind of the same payload again keeps this one's height until it
		// expires; only then can one count, in an epoch that can start.
		from := max(st.ExpiresAt+1, next)
		if st.EpochCommit == hex.EncodeToString(c.GetBytes()) && st.NextEpochAt > from {
			from = st.NextEpochAt
		}
		return fmt.Sprintf("the bind on chain since block %d lies outside its commitment's bind window: its reveal can never apply "+
			"(nothing was revealed); a bind of it counts again only from block %d (%s), once this one expired", st.Height, from, inBlocks(from-next))
	case BindNotInForce:
		if st.Commit == hex.EncodeToString(c.GetBytes()) {
			return fmt.Sprintf("a pending recovery commitment replaces yours at block %d, before a reveal could apply: recover once it is in force", st.PendingAt)
		}
		return "the bind is for a recovery commitment that is not the one in force: prepare again"
	case BindHold:
		return fmt.Sprintf("the bind window of your commitment's epoch closed at block %d; a bind counts again from block %d (%s), "+
			"when a new epoch can start", st.WindowEnd, st.NextEpochAt, inBlocks(st.NextEpochAt-next))
	}
	if c == (common.Address{}) {
		return fmt.Sprintf("send the bind; the reveal is possible %d blocks after it is included", common.RecoveryBindDelayBlocks)
	}
	s := fmt.Sprintf("a bind starts your commitment's bind epoch; only binds included in its first %d blocks count", common.RecoveryBindWindowBlocks)
	if st.EpochCommit == hex.EncodeToString(c.GetBytes()) && next < st.WindowEnd {
		s = fmt.Sprintf("a bind joins your commitment's running bind epoch only if it is included by block %d", st.WindowEnd-1)
	}
	if st.PendingAt != 0 {
		s += fmt.Sprintf("; a pending commitment replaces yours at block %d - the reveal must be included before then", st.PendingAt)
	}
	return s
}

// inBlocks is about how long n blocks take.
func inBlocks(n int64) string {
	d := time.Duration(n*common.BlockTimeInterval) * time.Second
	if d >= 24*time.Hour {
		return fmt.Sprintf("about %.1f days", d.Hours()/24)
	}
	return fmt.Sprintf("about %s", d.Round(time.Minute))
}

// Prepare plans the recovery (Make) and reads where its bind stands (RBND).
// A plan has one bind payload: only a bind inside its epoch's window is
// stored, so no copy of it can sit on chain where it never counts.
func Prepare(w *wallet.Wallet, keys wallet.RegisteredKeys, primaryPaused bool, defaultSchemes []string,
	call func(string, []byte) []byte, next int64) (Plan, BindState, error) {
	p, err := Make(w, keys, primaryPaused, defaultSchemes)
	if errors.Is(err, ErrCommitmentPending) {
		if st, rerr := ReadBind(call, [32]byte{}, w.MainAddress); rerr == nil && st.PendingAt > next {
			err = fmt.Errorf("%w: from block %d (%s)", err, st.PendingAt, inBlocks(st.PendingAt-next))
		}
	}
	if err != nil {
		return p, BindState{}, err
	}
	st, err := ReadBind(call, p.BindKey, w.MainAddress)
	return p, st, err
}

// BindLadder is a bind signed in advance at doubling gas prices (KEYS-12,
// review F7 a), all stamped at From, the first block that can include one: no
// key stays in memory while it waits, and every escalateBlocks the bind is not
// on chain the next price is sent, as the reveal is signed again. Every copy
// is its own transaction: each one a block includes pays its fee.
type BindLadder struct {
	Identity, Commit common.Address // Commit zero: an address opening
	Key              [32]byte
	From, Gas        int64
	Prices           []int64
	Bodies           [][]byte
	sentAt           int64
}

// LadderPrices are the gas prices a bind ladder is signed at - startPrice and
// each double up to maxPrice, while budget pays the fees of all the copies
// together - and that total: what the bind costs if every copy is included
// (each copy a block includes pays its fee). budget is the smaller of the
// payer's balance and the total the user allows.
func LadderPrices(gas, startPrice, maxPrice, budget int64) (prices []int64, total int64) {
	for p := startPrice; gas > 0 && p > 0 && p <= maxPrice && p <= (budget-total)/gas; p *= 2 {
		total += p * gas
		prices = append(prices, p)
	}
	return prices, total
}

// LadderCost says what a ladder of these prices costs, before anything is
// signed or sent.
func LadderCost(gas int64, prices []int64, total int64) string {
	if len(prices) == 0 {
		return "no copy fits"
	}
	return fmt.Sprintf("signed at gas prices %d to %d (%s to %s a copy), it costs at most %s if every copy is included",
		prices[0], prices[len(prices)-1], qwd(prices[0]*gas), qwd(prices[len(prices)-1]*gas), qwd(total))
}

func qwd(units int64) string {
	return fmt.Sprintf("%.8f QWD", float64(units)/math.Pow10(int(common.Decimals)))
}

// SignBindLadder signs the bind at the prices LadderPrices gives for budget,
// all at height from.
func SignBindLadder(identity, commit common.Address, key [32]byte, from, gas, startPrice, maxPrice, budget int64,
	sign func(price, height int64) ([]byte, error)) (*BindLadder, error) {
	prices, _ := LadderPrices(gas, startPrice, maxPrice, budget)
	if len(prices) == 0 {
		return nil, fmt.Errorf("the bind's fee at gas price %d (%s) is more than the paying account holds or the spending limit allows (%s)",
			startPrice, qwd(startPrice*gas), qwd(budget))
	}
	l := &BindLadder{Identity: identity, Commit: commit, Key: key, From: from, Gas: gas}
	for _, p := range prices {
		body, err := sign(p, from)
		if err != nil {
			l.Wipe()
			return nil, err
		}
		l.Prices, l.Bodies = append(l.Prices, p), append(l.Bodies, body)
	}
	return l, nil
}

// Wipe drops the signed copies.
func (l *BindLadder) Wipe() {
	for _, b := range l.Bodies {
		clear(b)
	}
	l.Bodies, l.Prices = nil, nil
}

// Plan says what the ladder costs and how long its tool must keep running,
// for a ladder signed on st at block next.
func (l *BindLadder) Plan(st BindState, next int64) string {
	sum := int64(0)
	for _, p := range l.Prices {
		sum += p * l.Gas
	}
	s := "The bind is " + LadderCost(l.Gas, l.Prices, sum) + "."
	if l.Commit == (common.Address{}) {
		return s + " Keep this running until the bind is on chain."
	}
	deadline := max(l.From, next) + common.RecoveryBindWindowBlocks - 1
	if st.EpochCommit == hex.EncodeToString(l.Commit.GetBytes()) && next < st.WindowEnd {
		deadline = st.WindowEnd - 1
	}
	if l.From > next {
		s += fmt.Sprintf(" It is held, with no key in memory, until block %d (%s), when a new bind epoch can start - "+
			"anyone who saw your recovery tag may start it then.", l.From, inBlocks(l.From-next))
	}
	return s + fmt.Sprintf(" Keep this running and online until the bind is on chain: it counts only if a block includes it "+
		"by block %d (%s); if it stops, run it again before then.", deadline, inBlocks(deadline-next))
}

// Poll sends the ladder's current copy unless RBND shows the bind: done once
// it is on chain inside its window, an error once it can no longer count.
func (l *BindLadder) Poll(call func(string, []byte) []byte) (pending bool, message string, err error) {
	var stat struct {
		Height *int64 `json:"height"`
	}
	reply := call("STAT", nil)
	if !bytes.HasPrefix(reply, common.StatDBPrefix[:]) || common.Unmarshal(reply, common.StatDBPrefix, &stat) != nil || stat.Height == nil {
		return true, "Waiting for the node height", nil
	}
	next := *stat.Height + 1
	st, err := ReadBind(call, l.Key, l.Identity)
	if err != nil {
		return true, "Waiting for the node's recovery bind record: " + err.Error(), nil
	}
	switch v := st.Verdict(l.Commit, next); {
	case v == BindCounts:
		l.Wipe()
		return false, "Bind on chain: " + st.Describe(v, l.Commit, next), nil
	case v == BindBurned || v == BindNotInForce || (v == BindHold && l.From < st.NextEpochAt):
		l.Wipe()
		return false, "", errors.New(st.Describe(v, l.Commit, next))
	}
	if next < l.From {
		return true, fmt.Sprintf("Holding the signed bind until block %d (%s); keep this running", l.From, inBlocks(l.From-next)), nil
	}
	if next-l.From > common.MaxTransactionAgeBlocks || len(l.Bodies) == 0 {
		l.Wipe()
		return false, "", errors.New("the signed bind aged out before a block included it: prepare and bind again")
	}
	if l.sentAt == 0 {
		l.sentAt = next
	}
	// A rewind can take next below sentAt: the starting price then (RF-8).
	i := min(max(int((next-l.sentAt)/escalateBlocks), 0), len(l.Bodies)-1)
	if err := clientrpc.TransactionAccepted(call("TRAN", l.Bodies[i])); err != nil {
		return true, fmt.Sprintf("Bind at gas price %d not taken: %v", l.Prices[i], err), nil
	}
	return true, fmt.Sprintf("Bind submitted at gas price %d; waiting for it on chain", l.Prices[i]), nil
}
