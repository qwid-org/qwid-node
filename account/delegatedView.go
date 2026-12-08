package account

import (
	"sort"
	"sync/atomic"

	"github.com/qwid-org/qwid-node/common"
)

// DelegatedView is the staking state's answer to every eligibility question a
// block at one height asks (stage 3E design section 2, DELTA-06): the
// delegated totals, each account's operator for that block, the top-128
// producers, the matured stake and the attesters, computed in ONE pass over
// the staking entries and one sort of the 256 totals. Block application
// builds one per block, the producer one per candidate and the nonce service
// one per (height, staking generation); before, every question walked every
// staking entry again (up to ~510 walks per block).
//
// Its answers are those of the functions it replaced (IsTop128StakingNode,
// IsEligibleDelegatedAccount, GetStakedInEligibleDelegatedAccounts,
// IsAttester): a node-local change, no verdict differs. A view is a copy:
// later changes of the staking state are not in it. A nil view answers
// false/0 to everything; ids outside 1..255 answer false/0.
type DelegatedView struct {
	height int64
	// Per delegated id 0..255.
	total     [256]int64
	op        [256][common.AddressLength]byte
	changedAt [256]int64
	validator [256]bool
	matured   [256]int64
	attester  [256]bool
	// eligibleStake is the sum of total over the validator ids.
	eligibleStake int64
	// eAll is the matured stake of the validators and attesters, eAtt that
	// of the attesters alone (stage 3E section 1.1: E_all, E_att).
	eAll, eAtt int64
}

// viewsBuilt counts NewDelegatedView calls, for the tests.
var viewsBuilt atomic.Int64

// ViewsBuiltForTest is the number of DelegatedView values built so far.
func ViewsBuiltForTest() int64 { return viewsBuilt.Load() }

// stakingGeneration moves whenever the live staking state may have changed:
// every mutation under stakingRWMutex's write lock (bumped before the lock is
// released) and every wholesale replacement of stakingState (snapshot
// load, rewind, start-up, genesis). A view memoised on (height, generation)
// is current while the generation stands.
var stakingGeneration atomic.Uint64

// StakingGeneration is the live staking state's generation.
func StakingGeneration() uint64 { return stakingGeneration.Load() }

// BumpStakingGeneration marks the live staking state as changed. Code that
// writes stakingState outside this package (genesis, start-up, test
// fixtures) calls it after its write.
func BumpStakingGeneration() { stakingGeneration.Add(1) }

// NewDelegatedView builds eligibility for height from the delegated records.
func NewDelegatedView(records *[256]Delegated, height int64) *DelegatedView {
	v := &DelegatedView{height: height}
	for id := range records {
		d := &records[id]
		v.total[id] = d.Total
		v.changedAt[id] = d.StakeChangedAt
		v.matured[id] = MaturedAt(d.Total, d.Schedule, height-1)
		v.op[id] = d.operatorAt(height)
	}
	return v.rank()
}

func (d *Delegated) operatorAt(height int64) [common.AddressLength]byte {
	if d.PendingSince > 0 && height >= d.PendingSince+common.OperatorChangeDelayBlocks {
		return d.PendingOperator
	}
	return d.Operator
}

func viewFromStakingAccounts(s *[256]StakingAccountsType, height int64) *DelegatedView {
	v := &DelegatedView{height: height}
	for id := range s {
		for _, staking := range s[id].AllStakingAccounts {
			v.total[id] += staking.StakedBalance
		}
		v.changedAt[id] = s[id].StakeChangedAt
		if id > 0 {
			v.op[id] = operatorAt(&s[id], height)
			v.matured[id] = maturedStakeOf(s, id, height-1, common.MinNumberOfBlocksInStake)
		}
	}
	return v.rank()
}

func (v *DelegatedView) rank() *DelegatedView {
	viewsBuilt.Add(1)
	order := make([]int, len(v.total))
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(i, j int) bool {
		a, b := order[i], order[j]
		if v.total[a] != v.total[b] {
			return v.total[a] > v.total[b]
		}
		if v.changedAt[a] != v.changedAt[b] {
			return v.changedAt[a] < v.changedAt[b]
		}
		return a < b
	})
	var none [common.AddressLength]byte
	for i, id := range order {
		if id == 0 {
			continue
		}
		rank := i + 1
		v.validator[id] = v.total[id] >= common.MinStakingForNode && v.op[id] != none && rank <= MaxActiveStakingNodes
		if v.validator[id] {
			v.eligibleStake += v.total[id]
			v.eAll += v.matured[id]
			continue
		}
		v.attester[id] = v.op[id] != none &&
			v.total[id] >= common.MinStakingForAttester &&
			v.matured[id] >= common.MinStakingForAttester
		if v.attester[id] {
			v.eAll += v.matured[id]
			v.eAtt += v.matured[id]
		}
	}
	return v
}

// LiveView is the view of the live staking state for the block at height.
func LiveView(height int64) *DelegatedView {
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	return NewDelegatedView(&liveStaking.delegated, height)
}

func inView(n int) bool { return n > 0 && n < 256 }

// Height is the height of the block the view answers for.
func (v *DelegatedView) Height() int64 {
	if v == nil {
		return 0
	}
	return v.height
}

// Total is the stake of delegated account n.
func (v *DelegatedView) Total(n int) int64 {
	if v == nil || !inView(n) {
		return 0
	}
	return v.total[n]
}

// Operator is n's operator for the view's block (OperatorAt; zero: none).
func (v *DelegatedView) Operator(n int) common.Address {
	var a common.Address
	if v == nil || !inView(n) {
		return a
	}
	_ = a.Init(v.op[n][:])
	return a
}

// IsEligible reports whether n can produce and vote, whoever operates it
// (IsEligibleDelegatedAccount).
func (v *DelegatedView) IsEligible(n int) bool {
	return v != nil && inView(n) && v.validator[n]
}

// IsTop128StakingNode reports whether op operates the eligible account n
// (account.IsTop128StakingNode).
func (v *DelegatedView) IsTop128StakingNode(n int, op common.Address) bool {
	return v.IsEligible(n) && v.op[n] == op.ByteValue
}

// Matured is n's stake matured over MinNumberOfBlocksInStake blocks before
// the view's block (MaturedStakeInDelegatedAccount at height-1).
func (v *DelegatedView) Matured(n int) int64 {
	if v == nil || !inView(n) {
		return 0
	}
	return v.matured[n]
}

// IsAttester reports whether op may attest for n (account.IsAttester).
func (v *DelegatedView) IsAttester(n int, op common.Address) bool {
	return v != nil && inView(n) && v.attester[n] && v.op[n] == op.ByteValue
}

// EligibleStake is the stake that can vote in the view's block
// (GetStakedInEligibleDelegatedAccounts).
func (v *DelegatedView) EligibleStake() int64 {
	if v == nil {
		return 0
	}
	return v.eligibleStake
}

// EAll is E_all of stage 3E section 1.1: the matured stake of every
// validator and attester account, the producer's own included - the
// denominator of the attestation bonus.
func (v *DelegatedView) EAll() int64 {
	if v == nil {
		return 0
	}
	return v.eAll
}

// EAtt is E_att of stage 3E section 1.1: the matured stake of every attester
// account - the denominator of the attestation pay.
func (v *DelegatedView) EAtt() int64 {
	if v == nil {
		return 0
	}
	return v.eAtt
}
