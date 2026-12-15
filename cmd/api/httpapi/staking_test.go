package httpapi

import (
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/cmd/api/node"
	"github.com/qwid-org/qwid-node/common"
)

func delegated(id int) [20]byte { return common.GetDelegatedAccountAddress(int16(id)).ByteValue }

// stakingEnv: delegated account 1 (operator 0x0a, three stakers summing to
// 3,000.00000007 QWD) produced blocks 1..4 with share 200 then 250, account 2
// (no operator, one staker) attested in block 3.
func stakingEnv(t *testing.T, cfg Config) *env {
	e := newEnv(t, cfg)
	e.f.AddBlockWith(1, 200, nil)
	e.f.AddBlockWith(1, 200, nil)
	e.f.AddBlockWith(1, 200, []int{2})
	e.f.AddBlockWith(1, 250, nil)
	e.sync()
	e.f.SetValidators([]node.Validator{
		{ID: 1, Address: delegated(1), Operator: [20]byte{0x0a}, TotalText: "3000.0000001", Stakers: 3,
			HasPending: true, PendingOperator: [20]byte{0x0b}, PendingFrom: 9000},
		{ID: 2, Address: delegated(2), TotalText: "1000", Stakers: 1},
	})
	e.f.SetStakers(1, []account.StakerRow{
		{Staker: [20]byte{1}, Stake: 100000000000}, {Staker: [20]byte{2}, Stake: 100000000000}, {Staker: [20]byte{3}, Stake: 100000000007}})
	e.f.SetStakers(2, []account.StakerRow{{Staker: [20]byte{4}, Stake: 100000000000}})
	return e
}

func validatorsOf(t *testing.T, r reply) []map[string]any {
	t.Helper()
	if r.Code != 200 {
		t.Fatalf("%d %s", r.Code, r.Raw)
	}
	var out []map[string]any
	for _, v := range r.Body["validators"].([]any) {
		out = append(out, v.(map[string]any))
	}
	return out
}

func TestValidatorsListsExactTotals(t *testing.T) {
	e := stakingEnv(t, Config{})
	r := e.get("/v1/validators")
	vs := validatorsOf(t, r)
	if r.Body["height"] != 4.0 || r.Body["indexedHeight"] != 4.0 || r.Body["window"] != 1000.0 || len(vs) != 2 {
		t.Fatalf("%s", r.Raw)
	}
	a := vs[0]
	if a["id"] != 1.0 || a["address"] != common.AddressText(delegated(1)) || a["addressHex"] != hexOf(func() []byte { d := delegated(1); return d[:] }()) ||
		a["totalStaked"] != "300000000007" || a["totalStakedApproximate"] != false || a["stakerCount"] != 3.0 ||
		a["hasOperator"] != true || a["operatorHex"] != "0a00000000000000000000000000000000000000" ||
		a["pendingOperatorHex"] != "0b00000000000000000000000000000000000000" || a["pendingOperatorFrom"] != 9000.0 {
		t.Fatalf("first %v", a)
	}
	st := a["stats"].(map[string]any)
	sh := st["rewardShare"].(map[string]any)
	if st["blocksProduced"] != 4.0 || st["attestations"] != 0.0 || st["lastBlockHeight"] != 4.0 ||
		sh["blocks"] != 4.0 || sh["last"] != 250.0 || sh["min"] != 200.0 || sh["max"] != 250.0 {
		t.Fatalf("stats %v", st)
	}
	b := vs[1]
	bs := b["stats"].(map[string]any)
	if b["hasOperator"] != false || b["operator"] != "" || b["totalStaked"] != "100000000000" ||
		bs["blocksProduced"] != 0.0 || bs["attestations"] != 1.0 || bs["lastAttestationHeight"] != 3.0 {
		t.Fatalf("second %v", b)
	}
	if _, has := bs["rewardShare"]; has {
		t.Fatal("a reward share for an account that produced nothing")
	}
	if _, has := b["pendingOperator"]; has {
		t.Fatal("pendingOperator served with none pending")
	}
}

func TestValidatorsApproximateAboveCap(t *testing.T) {
	e := stakingEnv(t, Config{})
	e.f.SetValidators([]node.Validator{{ID: 5, Address: delegated(5), TotalText: "1234567.5", Stakers: stakerSumCap + 1}})
	e.f.StakersCalls = 0
	vs := validatorsOf(t, e.get("/v1/validators"))
	if vs[0]["totalStaked"] != "123456750000000" || vs[0]["totalStakedApproximate"] != true {
		t.Fatalf("%v", vs[0])
	}
	if e.f.StakersCalls != 0 {
		t.Fatalf("%d staker pages read above the cap", e.f.StakersCalls)
	}
}

func TestValidatorsFloatTextNeverPassedOn(t *testing.T) {
	e := stakingEnv(t, Config{})
	// A total the node printed with an exponent is no decimal amount.
	e.f.SetValidators([]node.Validator{{ID: 5, Address: delegated(5), TotalText: "1e+15", Stakers: stakerSumCap + 1}})
	if r := e.get("/v1/validators"); r.Code != 503 {
		t.Fatalf("%d %s", r.Code, r.Raw)
	}
}

func TestValidatorsStakerPageFailureIs503(t *testing.T) {
	e := stakingEnv(t, Config{})
	e.f.FailAt("Stakers", 2, node.ErrNoAnswer)
	if r := e.get("/v1/validators"); r.Code != 503 {
		t.Fatalf("a failed staker page answered %d %s", r.Code, r.Raw)
	}
	// The failure stands only for its short pause, never as an answer.
	defer func(d time.Duration) { valFailPause = d }(valFailPause)
	valFailPause = 0
	if vs := validatorsOf(t, e.get("/v1/validators")); vs[1]["totalStaked"] != "100000000000" {
		t.Fatalf("%v", vs)
	}
}

func TestValidatorsCachedForOneInterval(t *testing.T) {
	e := stakingEnv(t, Config{})
	e.get("/v1/validators")
	n := e.f.ValidatorsCalls
	if r := e.get("/v1/validators"); r.Code != 200 || e.f.ValidatorsCalls != n {
		t.Fatalf("second request asked the node again (%d calls)", e.f.ValidatorsCalls-n)
	}
}

func TestValidatorsNodeDownIs503(t *testing.T) {
	e := stakingEnv(t, Config{})
	e.f.FailNext("Validators", node.ErrNoAnswer)
	if r := e.get("/v1/validators"); r.Code != 503 {
		t.Fatalf("%d", r.Code)
	}
}

func TestStakingPositions(t *testing.T) {
	e := stakingEnv(t, Config{})
	a := addr(7)
	e.f.SetPositions(a.ByteValue, []account.StakingPosition{
		{ID: 1, Accrued: 4, Locked: 50, Entry: account.StakingEntry{Stake: 200000000000, Rewards: 3, LastStakeHeight: 100, Operational: true,
			Locks: []account.Lock{{Amount: 60, Release: 2, InitBlock: 90, Sender: [20]byte{9}}}}},
		{ID: 3, Accrued: 0, Entry: account.StakingEntry{Stake: 0, Rewards: 11}},
	})
	r := e.get("/v1/accounts/" + txtAddr(7) + "/staking")
	if r.Code != 200 || r.Body["height"] != 4.0 || r.Body["pacingBlocks"] != float64(common.MinNumberOfBlocksInStake) {
		t.Fatalf("%d %s", r.Code, r.Raw)
	}
	if _, has := r.Body["minStake"]; has {
		t.Fatal("minStake served without a genesis file")
	}
	ps := r.Body["positions"].([]any)
	if len(ps) != 2 {
		t.Fatalf("%s", r.Raw)
	}
	p := ps[0].(map[string]any)
	if p["id"] != 1.0 || p["staked"] != "200000000000" || p["withdrawable"] != "7" || p["locked"] != "50" ||
		p["lastStakeHeight"] != 100.0 || p["nextChangeAt"] != float64(100+common.MinNumberOfBlocksInStake) || p["operational"] != true {
		t.Fatalf("position %v", p)
	}
	l := p["locks"].([]any)[0].(map[string]any)
	if l["amount"] != "60" || l["releasePerBlock"] != "2" || l["height"] != 90.0 || l["senderHex"] != "0900000000000000000000000000000000000000" {
		t.Fatalf("lock %v", l)
	}
	z := ps[1].(map[string]any)
	if z["staked"] != "0" || z["withdrawable"] != "11" || z["nextChangeAt"] != 0.0 {
		t.Fatalf("zero-stake position %v", z)
	}
	// No position: an empty list, not null.
	r = e.get("/v1/accounts/" + txtAddr(8) + "/staking")
	if l, ok := r.Body["positions"].([]any); r.Code != 200 || !ok || len(l) != 0 {
		t.Fatalf("%d %s", r.Code, r.Raw)
	}
}

func TestStakingMinStakeOnlyWithGenesis(t *testing.T) {
	e := stakingEnv(t, Config{Genesis: &GenesisInfo{BlockInterval: 10, MaxGasPrice: 100000, MinStake: 100000000000}})
	if r := e.get("/v1/accounts/" + txtAddr(7) + "/staking"); r.Body["minStake"] != "100000000000" {
		t.Fatalf("%s", r.Raw)
	}
}

func TestStakingNodeDownIs503(t *testing.T) {
	e := stakingEnv(t, Config{})
	e.f.FailNext("Positions", node.ErrNoAnswer)
	if r := e.get("/v1/accounts/" + txtAddr(7) + "/staking"); r.Code != 503 {
		t.Fatalf("%d %s", r.Code, r.Raw)
	}
	if r := e.get("/v1/accounts/zz/staking"); r.Code != 400 {
		t.Fatalf("bad address: %d", r.Code)
	}
}

func TestStakeRuleReason(t *testing.T) {
	reason, _ := refusalOf("transaction rejected: the current chain state does not allow this stake change, lock, reward withdrawal, cancellation or deployment (minimum stake ...)")
	if reason != "stake_rule" {
		t.Fatalf("reason %q", reason)
	}
}

// Audit 2026-12-15 S9: the staker pages one build of the list may read are
// bounded; past the bound an account's total is the node's own figure,
// flagged approximate, and the list is still complete.
func TestValidatorsStakerPagesBounded(t *testing.T) {
	e := stakingEnv(t, Config{})
	const accounts = 40
	perAccount := 3*stakerPage + 1 // four pages each: 160 in all, above the budget
	var vals []node.Validator
	for id := 1; id <= accounts; id++ {
		vals = append(vals, node.Validator{ID: id, Address: delegated(id), TotalText: "600.00000001", Stakers: perAccount})
		rows := make([]account.StakerRow, perAccount)
		for i := range rows {
			rows[i] = account.StakerRow{Staker: [20]byte{byte(id), byte(i >> 8), byte(i)}, Stake: 100000000}
		}
		e.f.SetStakers(id, rows)
	}
	e.f.SetValidators(vals)
	e.f.StakersCalls = 0
	vs := validatorsOf(t, e.get("/v1/validators"))
	if len(vs) != accounts {
		t.Fatalf("%d accounts listed, want all %d", len(vs), accounts)
	}
	if e.f.StakersCalls > stakerCallBudget {
		t.Fatalf("%d staker pages read, budget %d", e.f.StakersCalls, stakerCallBudget)
	}
	exact, approx := 0, 0
	for _, v := range vs {
		if v["totalStakedApproximate"] == true {
			approx++
			if v["totalStaked"] != "60000000001" {
				t.Fatalf("approximate total %v", v["totalStaked"])
			}
		} else {
			exact++
			if v["totalStaked"] != "60100000000" {
				t.Fatalf("exact total %v", v["totalStaked"])
			}
		}
	}
	if exact == 0 || approx == 0 {
		t.Fatalf("%d exact, %d approximate: want both (budget %d pages, %d needed)", exact, approx, stakerCallBudget, accounts*4)
	}
}
