package blocks

import (
	"math/big"
	"math/rand"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// AUD5-3E-3 (stage 3E design section 1, DELTA-02, DELTA-04): attestations
// weigh by the matured stake of their delegated accounts. Only attestations
// that count (ProofCounts) enter the bonus q and are paid, pro rata to their
// account's matured stake over all attester stake E_att; the bonus is
// A x 1000 / E_all. Everything is read from the parent's staking state
// through one view.

// withAttestations3E switches attestations on with the testnet's 3E values
// (slots 254, producer 900 per mille) and an attester minimum of 10 QWD.
func withAttestations3E(t *testing.T) {
	t.Helper()
	slots, perMille, minAtt := common.AttestationSlots, common.AttestationProducerPerMille, common.MinStakingForAttester
	common.AttestationSlots, common.AttestationProducerPerMille, common.MinStakingForAttester = 254, 900, 1_000_000_000
	t.Cleanup(func() {
		common.AttestationSlots, common.AttestationProducerPerMille, common.MinStakingForAttester = slots, perMille, minAtt
	})
}

// countingAttester is a registered identity holding only its primary key: no
// eligible spare, so its single-signed attestations count (ProofCounts).
// The test database must be open (primaryOnlyStageBKey or
// registeredStageBKey first).
func countingAttester(t *testing.T) stageBKey {
	t.Helper()
	k := freshPrimaryKey(t)
	registerKey(t, enclosed(t, k, k.addr, true))
	return k
}

// operate stakes amount of k's into delegated account id at height and makes
// k its operator.
func operate(t *testing.T, k common.Address, id int, amount, height int64) {
	defer account.TakeWriterForTest()()

	t.Helper()
	if err := account.Stake(k.ByteValue, id, amount, height, 1, true); err != nil {
		t.Fatal(err)
	}
	account.RecordTouchedOperatorCandidates(height)
	account.ResetOperatorTriggers()
}

// stakeParent is the parent at height 99 (hash 0x11) of the block the tests
// settle, with the current schemes in force.
func stakeParent(t *testing.T) Block {
	t.Helper()
	p := parentAt(t, 99)
	p.BlockHash = common.Hash{0x11}
	return p
}

func payTotal(s AttestationSettlement) int64 {
	sum := int64(0)
	for _, p := range s.Payees {
		sum += p.Pay
	}
	return sum
}

// Splitting stake over many attester accounts pays what one account of the
// same stake is paid, less the floors (design 1.7 (i)).
func TestAttestationPayIsProRataToMaturedStake(t *testing.T) {
	logger.InitLogger()
	withAttestations3E(t)
	primaryOnlyStageBKey(t) // opens the test database
	k := countingAttester(t)
	producer := testAddress(0x51)
	parent := stakeParent(t)
	const R = int64(4_140_000_000) // S = 414,000,000
	const S = int64(414_000_000)
	const ten = int64(1_000_000_000)

	initTestStaking()
	operate(t, producer, 1, common.MinStakingForNode, 40)
	atts := [][]byte{}
	for id := 2; id <= 255; id++ {
		operate(t, k.addr, id, ten, 40)
		atts = append(atts, attestationFor(t, k, uint8(id), 100, parent.BlockHash))
	}
	split, err := settle(account.LiveView(100), atts, parent, R)
	if err != nil {
		t.Fatal(err)
	}
	if len(split.Payees) != 254 {
		t.Fatalf("%d payees, want 254", len(split.Payees))
	}

	initTestStaking()
	operate(t, producer, 1, common.MinStakingForNode, 40)
	operate(t, k.addr, 2, 254*ten, 40)
	single, err := settle(account.LiveView(100), [][]byte{attestationFor(t, k, 2, 100, parent.BlockHash)}, parent, R)
	if err != nil {
		t.Fatal(err)
	}
	if got := payTotal(single); got != S {
		t.Fatalf("the single account is paid %d, want S = %d", got, S)
	}
	sum := payTotal(split)
	if sum > S {
		t.Fatalf("the split pays %d, above S = %d", sum, S)
	}
	if d := payTotal(single) - sum; d < 0 || d > 253 {
		t.Fatalf("the split pays %d, the single account %d: difference %d outside 0..253", sum, payTotal(single), d)
	}
	if split.Minted != R*900/1000+sum || single.Minted != R*900/1000+S {
		t.Fatalf("minted %d / %d, want the producer share plus the pay", split.Minted, single.Minted)
	}
}

// Validators' fresh oracle proofs no longer enter the bonus (owner decision
// 1): only attestations do.
func TestBonusFromAttesterStakeOnly(t *testing.T) {
	logger.InitLogger()
	withAttestations3E(t)
	primaryOnlyStageBKey(t)
	v := countingAttester(t)
	initTestStaking()
	operate(t, testAddress(0x51), 1, common.MinStakingForNode, 40)
	operate(t, v.addr, 2, common.MinStakingForNode, 40)
	parent := stakeParent(t)
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 100, PreviousHash: parent.BlockHash,
		DelegatedAccount: common.GetDelegatedAccountAddress(1)}}}
	bl.BaseBlock.OracleProofs = [][]byte{attestationFor(t, v, 2, 100, parent.BlockHash)}
	s, err := SettleAttestations(account.LiveView(100), bl, parent)
	if err != nil {
		t.Fatal(err)
	}
	if s.Q != 0 || len(s.Payees) != 0 {
		t.Fatalf("a validator's fresh proof gave q = %d and %d payees, want 0 and none", s.Q, len(s.Payees))
	}
	if CheckLottery(bl, parent) == nil && CheckLotteryWeighted(bl, parent, 0) != nil {
		t.Fatal("the precheck counted a bonus for a block without attestations")
	}
}

// q: 0 without counting attestations or without stake, 1000 at A = E_all,
// clamped above it and never a panic in bits.Div64 (Review Focus 3).
func TestQIsClampedAndZeroOnEmptyStake(t *testing.T) {
	cases := []struct {
		a, eAll, want int64
	}{
		{0, 0, 0},
		{0, 1_000_000, 0},
		{5, 0, 0},
		{5, -1, 0},
		{1_000_000, 1_000_000, 1000},
		{2_000_000, 1_000_000, 1000},     // a hand-made A > E_all
		{common.MaxTotalSupply, 1, 1000}, // hi >= E_all
		{common.MaxTotalSupply, common.MaxTotalSupply / 3, 1000}, // hi < E_all, quotient above 1000
		{1, 3, 333},
		{2_540 * 100_000_000, 1_002_540 * 100_000_000, 2},
	}
	for _, c := range cases {
		if got := attestationBonus(c.a, c.eAll); got != c.want {
			t.Errorf("attestationBonus(%d, %d) = %d, want %d", c.a, c.eAll, got, c.want)
		}
	}
	// C empty: q = 0 whatever the view.
	logger.InitLogger()
	withAttestations3E(t)
	primaryOnlyStageBKey(t)
	initTestStaking()
	operate(t, testAddress(0x51), 1, common.MinStakingForNode, 40)
	s, err := settle(account.LiveView(100), nil, stakeParent(t), 1_000_000)
	if err != nil || s.Q != 0 || len(s.Payees) != 0 || s.Minted != 900_000 {
		t.Fatalf("no attestation: %+v, %v; want q 0, no payee, the producer share minted", s, err)
	}
	// A = E_all: an attester alone with no validator stake in the view.
	k := countingAttester(t)
	initTestStaking()
	operate(t, k.addr, 2, 3_000_000_000, 40)
	parent := stakeParent(t)
	s, err = settle(account.LiveView(100), [][]byte{attestationFor(t, k, 2, 100, parent.BlockHash)}, parent, 1_000_000)
	if err != nil || s.Q != 1000 {
		t.Fatalf("A = E_all: q = %d (%v), want 1000", s.Q, err)
	}
}

// One attester, E_att its own stake: it is paid S exactly and the block mints
// R.
func TestSingleAttesterTakesWholeShare(t *testing.T) {
	logger.InitLogger()
	withAttestations3E(t)
	primaryOnlyStageBKey(t)
	k := countingAttester(t)
	initTestStaking()
	operate(t, testAddress(0x51), 1, common.MinStakingForNode, 40)
	operate(t, k.addr, 7, 5_000_000_000, 40)
	parent := stakeParent(t)
	const R = int64(4_140_000_001)
	s, err := settle(account.LiveView(100), [][]byte{attestationFor(t, k, 7, 100, parent.BlockHash)}, parent, R)
	if err != nil {
		t.Fatal(err)
	}
	Pp := R * 900 / 1000
	if len(s.Payees) != 1 || s.Payees[0].Pay != R-Pp || s.Payees[0].ID != 7 || s.Payees[0].Signer != k.addr.ByteValue {
		t.Fatalf("payees %+v, want account 7 paid S = %d", s.Payees, R-Pp)
	}
	if s.Minted != R {
		t.Fatalf("minted %d, want R = %d", s.Minted, R)
	}
}

// DELTA-04 (Review Focus 3): an attestation that does not count - its signer
// holds an eligible spare and the nonce carries no second signature - leaves
// the block valid, is not in C, is not paid and mints nothing.
func TestNonCountingAttestationNeitherCountedNorPaid(t *testing.T) {
	logger.InitLogger()
	withAttestations3E(t)
	dual := registeredStageBKey(t) // primary and spare: a single signature does not count
	counting := countingAttester(t)
	initTestStaking()
	operate(t, testAddress(0x51), 1, common.MinStakingForNode, 40)
	operate(t, dual.addr, 5, 3_000_000_000, 40)
	operate(t, counting.addr, 6, 1_000_000_000, 40)
	parent := stakeParent(t)
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 100, PreviousHash: parent.BlockHash,
		DelegatedAccount: common.GetDelegatedAccountAddress(1),
		Encryption1:      parent.GetHeader().Encryption1, Encryption2: parent.GetHeader().Encryption2}}}
	bl.BaseBlock.Attestations = [][]byte{
		attestationFor(t, dual, 5, 100, parent.BlockHash),
		attestationFor(t, counting, 6, 100, parent.BlockHash),
	}
	if err := AuthenticateAttestations(bl, parent, parent.GetHeader().Height); err != nil {
		t.Fatalf("the block carrying a non-counting attestation is invalid: %v", err)
	}
	view := account.LiveView(100)
	s, err := SettleAttestations(view, bl, parent)
	if err != nil {
		t.Fatalf("the block carrying a non-counting attestation is refused: %v", err)
	}
	R := account.GetReward(parent.GetBlockSupply())
	Pp := R * common.AttestationProducerPerMille / 1000
	// E_att holds both attesters; only account 6 is in C.
	wantPay := new(big.Int).Div(new(big.Int).Mul(big.NewInt(R-Pp), big.NewInt(1_000_000_000)), big.NewInt(4_000_000_000)).Int64()
	if len(s.Payees) != 1 || s.Payees[0].ID != 6 || s.Payees[0].Pay != wantPay {
		t.Fatalf("payees %+v, want only account 6 paid %d", s.Payees, wantPay)
	}
	if s.Minted != Pp+wantPay {
		t.Fatalf("minted %d, want %d: the non-counting attestation was minted for", s.Minted, Pp+wantPay)
	}
	if want := attestationBonus(1_000_000_000, view.EAll()); s.Q != want {
		t.Fatalf("q = %d, want %d from account 6 alone", s.Q, want)
	}
}

// Review Focus 2: an attester's stake that matured AT the parent counts, stake
// unstaked in the parent block does not, and a third-party lock unstaked in
// the parent block leaves the account's weight as it was (section 0).
func TestAttesterStakeChangedInParentBlock(t *testing.T) {
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	withAttestations3E(t)
	primaryOnlyStageBKey(t)
	k := countingAttester(t)
	b, payer := testAddress(0x61), testAddress(0x62)
	const h = int64(200) // the block; its parent is 199
	window := common.MinNumberOfBlocksInStake
	unit := int64(1_000_000_000)
	initTestStaking()
	operate(t, testAddress(0x51), 1, common.MinStakingForNode, 40)
	// account 5: 3 units, one of them unstaked in the parent block
	operate(t, k.addr, 5, 3*unit, 40)
	if err := account.Unstake(k.addr.ByteValue, 5, -unit, h-1, 1); err != nil {
		t.Fatal(err)
	}
	// and a third-party lock into account 5, released after one block and
	// unstaked by its recipient in the parent block
	L := common.MinStakingUser
	if err := account.StakeLockedFor(b.ByteValue, payer.ByteValue, 5, L, L, L, h-2, 2, 1); err != nil {
		t.Fatal(err)
	}
	if err := account.Unstake(b.ByteValue, 5, -L, h-1, 3); err != nil {
		t.Fatal(err)
	}
	// account 6: 2 units, and 3 more whose deposit leaves the window exactly
	// at the parent
	operate(t, k.addr, 6, 2*unit, 40)
	if err := account.Stake(k.addr.ByteValue, 6, 3*unit, h-1-window, 1, true); err != nil {
		t.Fatal(err)
	}
	// account 7: 2 units, and 4 more deposited one block later - still in
	// the window
	operate(t, k.addr, 7, 2*unit, 40)
	if err := account.Stake(k.addr.ByteValue, 7, 4*unit, h-window, 1, true); err != nil {
		t.Fatal(err)
	}
	view := account.LiveView(h)
	if got := view.Matured(5); got != 2*unit {
		t.Fatalf("account 5 weighs %d, want 2 units: 3 - 1 unstaked in the parent, the lock nothing", got)
	}
	if got := view.Matured(6); got != 5*unit {
		t.Fatalf("account 6 weighs %d, want 5 units: the deposit matured at the parent counts", got)
	}
	if got := view.Matured(7); got != 2*unit {
		t.Fatalf("account 7 weighs %d, want 2 units: the deposit one block later does not count", got)
	}
	if view.EAtt() != 9*unit {
		t.Fatalf("E_att %d, want the attesters' matured stake %d", view.EAtt(), 9*unit)
	}
	parent := parentAt(t, h-1)
	parent.BlockHash = common.Hash{0x12}
	s, err := settle(view, [][]byte{attestationFor(t, k, 5, h, parent.BlockHash)}, parent, 10_000_000)
	if err != nil {
		t.Fatal(err)
	}
	want := (10_000_000 - 9_000_000) * view.Matured(5) / view.EAtt()
	if len(s.Payees) != 1 || s.Payees[0].Pay != want || want != 1_000_000*2/9 {
		t.Fatalf("payees %+v, want account 5 paid %d by its parent-state weight", s.Payees, want)
	}
}

// Review Focus 1: the precheck judges a block without attestations with q = 0.
func TestPrecheckQZeroWithoutAttestations(t *testing.T) {
	parent := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 9}, BlockTimeStamp: 1_700_000_000}}
	del := common.GetDelegatedAccountAddress(1)
	for s := parent.GetBlockTimeStamp() + 1; s < parent.GetBlockTimeStamp()+100_000; s++ {
		ticket := lotteryHash(NonceMessage(s, del, parent, 10))
		if validProofWithBonus(ticket, 1000, 0) || !validProofWithBonus(ticket, 1000, 1000) {
			continue
		}
		bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 10, Difficulty: 1000, DelegatedAccount: del,
			SignatureMessage: NonceMessage(s, del, parent, 10)}, BlockTimeStamp: s}}
		if CheckLottery(bl, parent) == nil {
			t.Fatal("a plain block winning only with the full bonus passed the precheck")
		}
		bl.BaseBlock.Attestations = [][]byte{{1}}
		if err := CheckLottery(bl, parent); err != nil {
			t.Fatalf("with attestations the precheck allows the full bonus: %v", err)
		}
		return
	}
	t.Fatal("no second whose ticket wins only with the full bonus")
}

// Review Focus 1: whatever the binding settlement gives - any q in 0..1000
// from any weights - a block the binding rule accepts passes the precheck.
func TestPrecheckAcceptsWhatBindingAccepts(t *testing.T) {
	r := rand.New(rand.NewSource(33))
	parent := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 9}, BlockTimeStamp: 1_700_000_000}}
	del := common.GetDelegatedAccountAddress(3)
	accepted := 0
	for i := 0; i < 2000; i++ {
		s := parent.GetBlockTimeStamp() + 1 + int64(r.Intn(1_000_000))
		d := int32(800 + r.Intn(600))
		eAll := 1 + r.Int63n(common.MaxTotalSupply)
		a := r.Int63n(eAll + 1)
		withAtts := r.Intn(4) != 0
		q := int64(0)
		if withAtts {
			q = attestationBonus(a, eAll)
		}
		bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 10, Difficulty: d, DelegatedAccount: del,
			SignatureMessage: NonceMessage(s, del, parent, 10)}, BlockTimeStamp: s}}
		if withAtts {
			bl.BaseBlock.Attestations = [][]byte{{1}}
		}
		if CheckLotteryWeighted(bl, parent, q) != nil {
			continue
		}
		accepted++
		if err := CheckLottery(bl, parent); err != nil {
			t.Fatalf("second %d difficulty %d q %d (attestations %v): binding accepts, precheck refuses: %v", s, d, q, withAtts, err)
		}
	}
	if accepted == 0 {
		t.Fatal("no draw was accepted: the test judged nothing")
	}
}

// validProofWithBonus with q = 0 is the plain rule; q = 1000 doubles the
// threshold, and nothing above 1000 eases it further.
func TestValidProofWithBonusScales(t *testing.T) {
	limit := new(big.Int).Lsh(big.NewInt(1), 126) // difficulty 200: num <= 2^126
	justAbove := hashWithLotteryValue(new(big.Int).Add(limit, big.NewInt(1)))
	if validProofWithBonus(justAbove, 200, 0) || !validProofWithBonus(hashWithLotteryValue(limit), 200, 0) {
		t.Fatal("q = 0 is not the plain threshold")
	}
	twice := new(big.Int).Lsh(limit, 1)
	if !validProofWithBonus(hashWithLotteryValue(twice), 200, 1000) ||
		validProofWithBonus(hashWithLotteryValue(new(big.Int).Add(twice, big.NewInt(1))), 200, 1000) {
		t.Fatal("q = 1000 does not double the threshold exactly")
	}
	if validProofWithBonus(hashWithLotteryValue(new(big.Int).Add(twice, big.NewInt(1))), 200, 5000) {
		t.Fatal("q above 1000 eased the threshold further")
	}
	oneAndHalf := new(big.Int).Add(limit, new(big.Int).Rsh(limit, 1))
	if !validProofWithBonus(hashWithLotteryValue(oneAndHalf), 200, 500) ||
		validProofWithBonus(hashWithLotteryValue(new(big.Int).Add(oneAndHalf, big.NewInt(1))), 200, 500) {
		t.Fatal("q = 500 does not scale the threshold by 1.5")
	}
}

// ProofCounts is ProofCountsAsOf at the parent's height.
func TestProofCountsIsAsOfTheParent(t *testing.T) {
	logger.InitLogger()
	withAttestations3E(t)
	dual := registeredStageBKey(t)
	parent := stakeParent(t)
	tx, err := decodeProof(attestationFor(t, dual, 5, 100, parent.BlockHash))
	if err != nil {
		t.Fatal(err)
	}
	if ProofCounts(tx, parent) != ProofCountsAsOf(tx, parent, parent.GetHeader().Height) {
		t.Fatal("ProofCounts differs from ProofCountsAsOf at the parent")
	}
	if ProofCountsAsOf(tx, parent, parent.GetHeader().Height) {
		t.Fatal("a single-signed nonce of a holder of an eligible spare counts")
	}
	// Before the spare existed (there is no such height for a key of
	// height 0): the registry as of -1 holds no spare, the nonce counts.
	if !ProofCountsAsOf(tx, parent, -1) {
		t.Fatal("ProofCountsAsOf does not read the registry as of the height it is given")
	}
}
