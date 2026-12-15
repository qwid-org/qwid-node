package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/qwid-org/qwid-node/cmd/api/node"
	"github.com/qwid-org/qwid-node/common"
)

const (
	// statsWindow is how many blocks below the indexed height the validator
	// statistics cover.
	statsWindow = 1000
	// stakerSumCap: up to this many stakers an account's total is the exact
	// sum of its stakers (pages of stakerPage); above it the node's own
	// decimal figure, which it makes from a float, flagged approximate.
	stakerSumCap = 10000
	stakerPage   = 200
	// stakerCallBudget is the staker pages one build of the validators list
	// may read in all (audit 2026-12-15 S9): 24,000 stakers summed exactly.
	// The build runs one call at a time while every waiting request waits
	// for it; without a bound, 255 accounts of up to 51 pages each outlasted
	// a block, the tip moved under the build and the route answered 503 for
	// good while still loading the node. Past the budget an account's total
	// is the node's own figure, flagged approximate.
	stakerCallBudget = 120
)

// errStakerBudget: the build's page budget ran out inside this account.
var errStakerBudget = errors.New("staker page budget used up")

// exactTotal sums the stakers of a delegated account. The node's VALS reply
// carries the total only as a float.
func (sv *server) exactTotal(id int, budget *int) (int64, error) {
	var sum int64
	var after [20]byte
	for page := 0; page <= stakerSumCap/stakerPage+1; page++ {
		if *budget <= 0 {
			return 0, errStakerBudget
		}
		*budget--
		rows, more, err := sv.n.Stakers(id, after, stakerPage)
		if err != nil {
			return 0, err
		}
		for _, r := range rows {
			var ok bool
			if sum, ok = common.AddInt64Checked(sum, r.Stake); !ok {
				return 0, node.ErrNoAnswer
			}
		}
		if !more || len(rows) == 0 {
			return sum, nil
		}
		after = rows[len(rows)-1].Staker
	}
	return 0, node.ErrNoAnswer // the account grew past the cap between the reads
}

func (sv *server) cacheInterval() time.Duration {
	if g := sv.cfg.Genesis; g != nil && g.BlockInterval > 0 {
		return time.Duration(g.BlockInterval) * time.Second
	}
	return 10 * time.Second
}

// validatorsBody reads the node around one tip. retry: the tip moved.
func (sv *server) validatorsBody() (body map[string]any, retry bool, err error) {
	before, err := sv.n.Tip()
	if err != nil {
		return nil, false, err
	}
	vals, err := sv.n.Validators()
	if err != nil {
		return nil, false, err
	}
	list := make([]map[string]any, 0, len(vals))
	totals := make([]int64, len(vals))
	approx := make([]bool, len(vals))
	budget := stakerCallBudget
	for i, v := range vals {
		// An account the remaining budget cannot cover is not started: its
		// pages would be read for nothing.
		pages := v.Stakers/stakerPage + 1
		if v.Stakers <= stakerSumCap && pages <= budget {
			totals[i], err = sv.exactTotal(v.ID, &budget)
			if err == nil {
				continue
			}
			if !errors.Is(err, errStakerBudget) {
				return nil, false, err
			}
		}
		if totals[i], err = common.ParseUnits(v.TotalText, common.Decimals); err != nil {
			return nil, false, node.ErrNoAnswer
		}
		approx[i] = true
	}
	after, err := sv.n.Tip()
	if err != nil {
		return nil, false, err
	}
	if after != before {
		return nil, true, nil
	}
	stats, indexed, err := sv.s.Stats(statsWindow)
	if err != nil {
		return nil, false, err
	}
	for i, v := range vals {
		st := stats[v.ID]
		sj := map[string]any{"blocksProduced": st.Blocks, "attestations": st.Attestations,
			"lastBlockHeight": st.LastBlockHeight, "lastBlockTime": st.LastBlockTime,
			"lastAttestationHeight": st.LastAttestationHeight}
		if st.ShareBlocks > 0 {
			sj["rewardShare"] = map[string]any{"blocks": st.ShareBlocks, "last": st.ShareLast, "min": st.ShareMin, "max": st.ShareMax}
		}
		j := map[string]any{"id": v.ID,
			"hasOperator": v.Operator != ([20]byte{}), "totalStaked": amountText(totals[i]),
			"totalStakedApproximate": approx[i], "stakerCount": v.Stakers, "stats": sj}
		putAddress(j, "address", v.Address)
		putAddressOrEmpty(j, "operator", v.Operator)
		if v.HasPending {
			// The zero address here means "to none": empty in both forms.
			putAddressOrEmpty(j, "pendingOperator", v.PendingOperator)
			j["pendingOperatorFrom"] = v.PendingFrom
		}
		list = append(list, j)
	}
	return map[string]any{"height": after.Height, "indexedHeight": indexed, "window": statsWindow, "validators": list}, false, nil
}

// valFailPause is how long a failed build of the validators list stands:
// requests waiting behind it do not each repeat it.
var valFailPause = time.Second

// validators lists every delegated account holding stake with what the
// indexed blocks say about it. Built at most once a block interval.
func (sv *server) validators(w http.ResponseWriter, r *http.Request) {
	// The answer is written after the lock is released: a client that stops
	// reading must not hold the route for everyone. A stored body is never
	// changed, so several writers may encode it at once.
	if body := sv.validatorsCached(); body != nil {
		writeJSON(w, body)
		return
	}
	nodeDown(w)
}

// validatorsCached is the list, built when the stored one is older than a
// block interval, or nil when the node cannot be read now.
func (sv *server) validatorsCached() map[string]any {
	sv.valMu.Lock()
	defer sv.valMu.Unlock()
	if sv.valBody != nil && time.Since(sv.valAt) < sv.cacheInterval() {
		return sv.valBody
	}
	if time.Since(sv.valFailAt) < valFailPause {
		return nil
	}
	for try := 0; try < accountTries; try++ {
		body, retry, err := sv.validatorsBody()
		if err != nil {
			break
		}
		if retry {
			continue
		}
		sv.valBody, sv.valAt = body, time.Now()
		return body
	}
	sv.valFailAt = time.Now()
	return nil
}

// staking answers an account's staking positions as the node holds them.
func (sv *server) staking(w http.ResponseWriter, r *http.Request) {
	a, ok := addressOf(w, r)
	if !ok {
		return
	}
	for try := 0; try < accountTries; try++ {
		before, err := sv.n.Tip()
		if err != nil {
			break
		}
		ps, err := sv.n.Positions(a)
		if err != nil {
			break
		}
		after, err := sv.n.Tip()
		if err != nil {
			break
		}
		if after != before {
			continue
		}
		list := make([]map[string]any, 0, len(ps))
		for _, p := range ps {
			e := p.Entry
			withdrawable, ok := common.AddInt64Checked(e.Rewards, p.Accrued)
			if !ok {
				nodeDown(w)
				return
			}
			next := int64(0)
			if e.LastStakeHeight > 0 {
				next = e.LastStakeHeight + common.MinNumberOfBlocksInStake
			}
			locks := make([]map[string]any, 0, len(e.Locks))
			for _, l := range e.Locks {
				lock := map[string]any{"amount": amountText(l.Amount), "releasePerBlock": amountText(l.Release), "height": l.InitBlock}
				putAddress(lock, "sender", l.Sender)
				locks = append(locks, lock)
			}
			d := common.GetDelegatedAccountAddress(int16(p.ID))
			pos := map[string]any{"id": p.ID, "staked": amountText(e.Stake),
				"withdrawable": amountText(withdrawable), "locked": amountText(p.Locked),
				"lastStakeHeight": e.LastStakeHeight, "nextChangeAt": next, "operational": e.Operational, "locks": locks}
			putAddress(pos, "address", d.ByteValue)
			list = append(list, pos)
		}
		body := map[string]any{"height": after.Height, "pacingBlocks": common.MinNumberOfBlocksInStake, "positions": list}
		if g := sv.cfg.Genesis; g != nil && g.MinStake > 0 {
			body["minStake"] = amountText(g.MinStake)
		}
		writeJSON(w, body)
		return
	}
	nodeDown(w)
}
