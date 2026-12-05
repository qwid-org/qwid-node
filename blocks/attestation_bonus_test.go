package blocks

import (
	"math/big"
	"math/rand"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// hashWithLotteryValue builds a hash whose 128-bit lottery value (the AND of
// its halves) is exactly v.
func hashWithLotteryValue(v *big.Int) common.Hash {
	var h common.Hash
	b := v.FillBytes(make([]byte, 16))
	copy(h[:16], b)
	for i := 16; i < 32; i++ {
		h[i] = 0xff
	}
	return h
}

func withBonusDenominator(t *testing.T, d int64) {
	t.Helper()
	saved := common.AttestationBonusDenominator
	common.AttestationBonusDenominator = d
	t.Cleanup(func() { common.AttestationBonusDenominator = saved })
}

// Without attestations the rule is exactly the former one.
func TestLotteryBonusZeroIsThePlainRule(t *testing.T) {
	withBonusDenominator(t, 254)
	r := rand.New(rand.NewSource(7))
	for i := 0; i < 20000; i++ {
		var h common.Hash
		r.Read(h[:])
		for j := 0; j < r.Intn(17); j++ {
			h[j], h[j+16] = 0, 0
		}
		d := int32(r.Intn(1400) + 1)
		if validProofWithAttestations(h, d, 0) != validProof(h, d) {
			t.Fatalf("hash %x difficulty %d: zero attestations changed the verdict", h, d)
		}
	}
}

// The threshold scales by (1 + a/D): a full set of attestations doubles it.
func TestFullAttestationsDoubleTheThreshold(t *testing.T) {
	withBonusDenominator(t, 254)
	// difficulty 200: num^10 <= 2^1260, i.e. num <= 2^126.
	limit := new(big.Int).Lsh(big.NewInt(1), 126)
	justAbove := hashWithLotteryValue(new(big.Int).Add(limit, big.NewInt(1)))
	if validProofWithAttestations(justAbove, 200, 0) {
		t.Fatal("a ticket above the plain threshold wins without attestations")
	}
	if !validProofWithAttestations(justAbove, 200, 254) {
		t.Fatal("a ticket just above the plain threshold loses with a full set of attestations")
	}
	twice := new(big.Int).Lsh(limit, 1)
	if !validProofWithAttestations(hashWithLotteryValue(twice), 200, 254) {
		t.Fatal("a ticket at twice the plain threshold loses with a full set")
	}
	if validProofWithAttestations(hashWithLotteryValue(new(big.Int).Add(twice, big.NewInt(1))), 200, 254) {
		t.Fatal("a full set of attestations eased the threshold more than twofold")
	}
	// Above the denominator the bonus does not grow.
	if validProofWithAttestations(hashWithLotteryValue(new(big.Int).Add(twice, big.NewInt(1))), 200, 1000) {
		t.Fatal("attestations beyond the denominator eased the threshold further")
	}
}

// Every attestation helps: half the set scales the threshold by 1.5.
func TestHalfTheAttestationsScaleTheThresholdByOneAndAHalf(t *testing.T) {
	withBonusDenominator(t, 254)
	limit := new(big.Int).Lsh(big.NewInt(1), 126)
	oneAndHalf := new(big.Int).Add(limit, new(big.Int).Rsh(limit, 1))
	if !validProofWithAttestations(hashWithLotteryValue(oneAndHalf), 200, 127) {
		t.Fatal("half the attestations do not scale the threshold by 1.5")
	}
	if validProofWithAttestations(hashWithLotteryValue(new(big.Int).Add(oneAndHalf, big.NewInt(1))), 200, 127) {
		t.Fatal("half the attestations scale the threshold by more than 1.5")
	}
	if validProofWithAttestations(hashWithLotteryValue(oneAndHalf), 200, 126) {
		t.Fatal("one attestation fewer still reaches 1.5")
	}
}

func withAttestationsEnabled(t *testing.T) {
	t.Helper()
	saved := common.AttestationSlots
	common.AttestationSlots = 127
	t.Cleanup(func() { common.AttestationSlots = saved })
}

// attestationFor is k's nonce for delegated account id at height, built on
// parentHash.
func attestationFor(t *testing.T, k stageBKey, id uint8, height int64, parentHash common.Hash) []byte {
	t.Helper()
	tx := nonceTxFor(id, height, 0, 0)
	copy(tx.TxData.OptData[8:8+common.HashLength], parentHash.GetBytes())
	tx.TxParam = transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1}
	k.signNonce(t, tx)
	return tx.GetBytes()
}

func TestAttestationCountCountsFreshDistinctOtherAccounts(t *testing.T) {
	withAttestationsEnabled(t)
	k := registeredStageBKey(t)
	parent := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 9}}}
	parent.BlockHash = common.Hash{0x11}
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{
		Height: 10, PreviousHash: parent.BlockHash, DelegatedAccount: common.GetDelegatedAccountAddress(1)}}}
	bl.BaseBlock.Attestations = [][]byte{
		attestationFor(t, k, 2, 10, parent.BlockHash),
		attestationFor(t, k, 3, 10, parent.BlockHash),
		attestationFor(t, k, 3, 10, parent.BlockHash),  // the same account again
		attestationFor(t, k, 4, 9, parent.BlockHash),   // another height
		attestationFor(t, k, 5, 10, common.Hash{0x22}), // another parent
	}
	bl.BaseBlock.OracleProofs = [][]byte{
		attestationFor(t, k, 1, 10, parent.BlockHash), // the producer's own
		attestationFor(t, k, 6, 10, parent.BlockHash), // a validator's fresh nonce
		attestationFor(t, k, 7, 8, parent.BlockHash),  // an older validator nonce
	}
	if got := attestationCount(bl, parent); got != 3 {
		t.Fatalf("attestationCount = %d, want 3 (accounts 2, 3 and 6)", got)
	}
	common.AttestationSlots = 0
	if got := attestationCount(bl, parent); got != 0 {
		t.Fatalf("with attestations off attestationCount = %d, want 0", got)
	}
}

func TestAttestationsSurviveTheWireWhenEnabled(t *testing.T) {
	withAttestationsEnabled(t)
	k, parent := headerTestSetup(t)
	bl := signedTestBlock(t, k, 10, parent, common.Hash{})
	bl.BaseBlock.Attestations = [][]byte{{1, 2, 3}, {4, 5}}
	bl = resealTestBlock(t, k, bl)
	got, err := Block{}.GetFromBytes(bl.GetBytes())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.BaseBlock.Attestations) != 2 || got.BaseBlock.Attestations[1][1] != 5 {
		t.Fatalf("attestations lost on the wire: %v", got.BaseBlock.Attestations)
	}
	withoutAtts := got
	withoutAtts.BaseBlock.Attestations = nil
	h1, _ := got.BaseBlock.CalcBodyHash()
	h2, _ := withoutAtts.BaseBlock.CalcBodyHash()
	if h1 == h2 {
		t.Fatal("the body hash does not cover the attestations")
	}
}

// With attestations off the block encoding is the former one, byte for byte.
func TestDisabledAttestationsKeepTheFormerEncoding(t *testing.T) {
	k, parent := headerTestSetup(t)
	bl := signedTestBlock(t, k, 10, parent, common.Hash{})
	before := len(bl.GetBytes())
	common.AttestationSlots = 127
	after := len(bl.GetBytes())
	common.AttestationSlots = 0
	if after != before+4 {
		t.Fatalf("encoding with attestations on is %d bytes, off %d; want exactly the 4-byte count more", after, before)
	}
}

// A ticket that loses the plain draw wins once the block embeds the
// attestations that ease its threshold - and only then.
func TestCheckLotteryCountsTheEmbeddedAttestations(t *testing.T) {
	withAttestationsEnabled(t)
	withBonusDenominator(t, 1) // one attestation doubles the threshold
	k, parent := headerTestSetup(t)
	bl := signedTestBlock(t, k, 10, parent, common.Hash{})
	bl.BaseBlock.BaseHeader.Difficulty = 1000
	del := bl.GetHeader().DelegatedAccount
	found := false
	for s := parent.GetBlockTimeStamp() + 1; s < parent.GetBlockTimeStamp()+5000; s++ {
		ticket := lotteryHash(NonceMessage(s, k.addr, del, parent, 10))
		if !validProof(ticket, 1000) && validProofWithAttestations(ticket, 1000, 1) {
			bl.BaseBlock.BlockTimeStamp = s
			found = true
			break
		}
	}
	if !found {
		t.Skip("no second in range whose ticket only an attestation makes win")
	}
	without := resealTestBlock(t, k, bl)
	if CheckLottery(without, parent) == nil {
		t.Fatal("a losing ticket won without attestations")
	}
	bl.BaseBlock.Attestations = [][]byte{attestationFor(t, k, 5, 10, parent.BlockHash)}
	with := resealTestBlock(t, k, bl)
	if err := CheckLottery(with, parent); err != nil {
		t.Fatalf("the embedded attestation did not ease the threshold: %v", err)
	}
}

// WinningSecond, told how many attestations the producer holds, offers a
// second that only those attestations make win.
func TestWinningSecondCountsTheAttestationsHeld(t *testing.T) {
	withAttestationsEnabled(t)
	withBonusDenominator(t, 1)
	k, parent := headerTestSetup(t)
	parent.BaseBlock.BaseHeader.Difficulty = 1000
	del := common.GetDelegatedAccountAddress(1)
	pts := parent.GetBlockTimeStamp()
	for s := pts + 1; s < pts+5000; s++ {
		d := AdjustDifficulty(1000, s-pts)
		ticket := lotteryHash(NonceMessage(s, k.addr, del, parent, 10))
		if validProof(ticket, d) || !validProofWithAttestations(ticket, d, 1) {
			continue
		}
		if _, _, ok := WinningSecond(parent, k.addr, del, 10, s, s, 0); ok {
			t.Fatal("a second that loses the plain draw was offered without attestations")
		}
		if ts, diff, ok := WinningSecond(parent, k.addr, del, 10, s, s, 1); !ok || ts != s || diff != d {
			t.Fatal("WinningSecond does not count the attestations the producer holds")
		}
		return
	}
	t.Skip("no second in range whose ticket only an attestation makes win")
}

// The producer counts the candidate it is about to build exactly as
// validators count the block.
func TestCandidateAttestationCountMatchesTheBlock(t *testing.T) {
	withAttestationsEnabled(t)
	k, parent := headerTestSetup(t)
	atts := [][]byte{attestationFor(t, k, 5, 10, parent.BlockHash), attestationFor(t, k, 6, 10, parent.BlockHash)}
	proofs := [][]byte{attestationFor(t, k, 7, 10, parent.BlockHash), attestationFor(t, k, 1, 10, parent.BlockHash)}
	got := CandidateAttestationCount(parent, 10, common.GetDelegatedAccountAddress(1), proofs, atts)
	if got != 3 {
		t.Fatalf("CandidateAttestationCount = %d, want 3", got)
	}
}
