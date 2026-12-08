package account

import (
	"math/rand"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// AUD5-3E-1 (design section 0): matured stake is floored per staking entry. A
// third-party lock released after one block and unstaked at once leaves a
// deposit in the recipient entry's window with no balance behind it; it must
// count zero for that entry and never lower another entry's contribution.

func TestThirdPartyLockUnstakeDoesNotUnmatureAccount(t *testing.T) {
	defer TakeWriterForTest()()

	logger.InitLogger()
	defer logger.CloseLogger()
	withStakingTestDB(t)
	initTestStakingAccounts()
	ResetOperatorTriggers()
	const id = 5
	owner := attesterTestOperator(21)
	b := attesterTestOperator(22)
	payer := attesterTestOperator(23)
	if err := Stake(owner.ByteValue, id, common.MinStakingForNode, 40, 1, true); err != nil {
		t.Fatal(err)
	}
	RecordTouchedOperatorCandidates(40)
	L := common.MinStakingUser
	if err := StakeLockedFor(b.ByteValue, payer.ByteValue, id, L, L, L, 100, 2, 1); err != nil {
		t.Fatal(err)
	}
	if err := Unstake(b.ByteValue, id, -L, 101, 3); err != nil {
		t.Fatalf("the recipient could not unstake its released lock: %v", err)
	}
	if err := StoreViewInputsForTest(101); err != nil {
		t.Fatal(err)
	}

	for h := int64(101); h <= 137; h++ {
		snap, _, err := HistoricalView(h+1, 36)
		if err != nil {
			t.Fatal(err)
		}
		if got := MaturedStakeInDelegatedAccount(id, h); got != common.MinStakingForNode {
			t.Fatalf("live matured stake at %d is %d, want %d", h, got, common.MinStakingForNode)
		}
		if got := snap.Matured(id); got != common.MinStakingForNode {
			t.Fatalf("snapshot matured stake at %d is %d, want %d", h, got, common.MinStakingForNode)
		}
		if !IsTop128StakingNode(id, owner, h+1) || !snap.IsTop128StakingNode(id, owner) {
			t.Fatalf("the owner is not the eligible operator at %d", h+1)
		}
		if IsAttester(id, owner, h+1) || snap.IsAttester(id, owner) {
			t.Fatalf("a validator account became an attester at %d", h+1)
		}
	}
}

// the per-entry floor, against an independent statement of the rule.
func TestMaturedStakePerEntryFloor(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	const window = int64(36)
	entry := func(balance int64, deposits map[int64][]int64) legacyStakingAccount {
		sa := legacyStakingAccount{StakingAccount: StakingAccount{StakedBalance: balance}, StakingDetails: map[int64][]StakingDetail{}}
		for h, amts := range deposits {
			for _, a := range amts {
				sa.StakingDetails[h] = append(sa.StakingDetails[h], StakingDetail{Amount: a})
			}
		}
		return sa
	}
	var s [256]StakingAccountsType
	for i := range s {
		s[i].AllStakingAccounts = map[[common.AddressLength]byte]legacyStakingAccount{}
	}
	put := func(n int, id byte, sa legacyStakingAccount) {
		s[n].AllStakingAccounts[[common.AddressLength]byte{id}] = sa
	}

	// own deposit in the window counts against its own entry only
	put(1, 1, entry(1000, map[int64][]int64{95: {300}}))
	put(1, 2, entry(500, nil))
	if got := maturedStakeOf(&s, 1, 100, window); got != 700+500 {
		t.Fatalf("own deposit: %d, want 1200", got)
	}
	// an entry whose deposits exceed its balance contributes 0 and no more
	put(2, 1, entry(0, map[int64][]int64{99: {400}}))
	put(2, 2, entry(900, nil))
	if got := maturedStakeOf(&s, 2, 100, window); got != 900 {
		t.Fatalf("overdrawn entry lowered another: %d, want 900", got)
	}
	// deposits outside the window and key 0 never subtract
	put(3, 1, entry(1000, map[int64][]int64{0: {700}, 50: {200}, 101: {100}}))
	if got := maturedStakeOf(&s, 3, 100, window); got != 1000 {
		t.Fatalf("outside the window: %d, want 1000", got)
	}
	// negative details are not deposits
	put(4, 1, entry(1000, map[int64][]int64{99: {-300, 100}}))
	if got := maturedStakeOf(&s, 4, 100, window); got != 900 {
		t.Fatalf("negative detail: %d, want 900", got)
	}
	if maturedStakeOf(&s, 0, 100, window) != 0 || maturedStakeOf(&s, 256, 100, window) != 0 {
		t.Fatal("out-of-range delegated account has matured stake")
	}

	rng := rand.New(rand.NewSource(3))
	for iter := 0; iter < 200; iter++ {
		var st [256]StakingAccountsType
		st[7].AllStakingAccounts = map[[common.AddressLength]byte]legacyStakingAccount{}
		height := int64(rng.Intn(300))
		for e := 0; e < 1+rng.Intn(6); e++ {
			dep := map[int64][]int64{}
			for d := 0; d < rng.Intn(5); d++ {
				k := int64(rng.Intn(320))
				dep[k] = []int64{int64(rng.Intn(1000)) - 100}
			}
			st[7].AllStakingAccounts[[common.AddressLength]byte{byte(e + 1)}] = entry(int64(rng.Intn(1500)), dep)
		}
		want := int64(0)
		for _, sa := range st[7].AllStakingAccounts {
			sub := int64(0)
			for _, ha := range MaturityWindowDeposits(sa, height, window) {
				sub += ha.Amount
			}
			if v := sa.StakedBalance - sub; v > 0 {
				want += v
			}
		}
		if got := maturedStakeOf(&st, 7, height, window); got != want {
			t.Fatalf("iteration %d: %d, want %d", iter, got, want)
		}
	}
}
