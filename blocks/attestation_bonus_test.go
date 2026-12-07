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

// Without attestations the rule is exactly the former one.
func TestLotteryBonusZeroIsThePlainRule(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	for i := 0; i < 20000; i++ {
		var h common.Hash
		r.Read(h[:])
		for j := 0; j < r.Intn(17); j++ {
			h[j], h[j+16] = 0, 0
		}
		d := int32(r.Intn(1400) + 1)
		if validProofWithBonus(h, d, 0) != validProof(h, d) {
			t.Fatalf("hash %x difficulty %d: zero attestations changed the verdict", h, d)
		}
	}
}

// The threshold scales by (1 + q/1000): the full bonus doubles it.
func TestFullBonusDoublesTheThreshold(t *testing.T) {
	// difficulty 200: num^10 <= 2^1260, i.e. num <= 2^126.
	limit := new(big.Int).Lsh(big.NewInt(1), 126)
	justAbove := hashWithLotteryValue(new(big.Int).Add(limit, big.NewInt(1)))
	if validProofWithBonus(justAbove, 200, 0) {
		t.Fatal("a ticket above the plain threshold wins without a bonus")
	}
	if !validProofWithBonus(justAbove, 200, 1000) {
		t.Fatal("a ticket just above the plain threshold loses with the full bonus")
	}
	twice := new(big.Int).Lsh(limit, 1)
	if !validProofWithBonus(hashWithLotteryValue(twice), 200, 1000) {
		t.Fatal("a ticket at twice the plain threshold loses with the full bonus")
	}
	if validProofWithBonus(hashWithLotteryValue(new(big.Int).Add(twice, big.NewInt(1))), 200, 1000) {
		t.Fatal("the full bonus eased the threshold more than twofold")
	}
	// Above the resolution the bonus does not grow.
	if validProofWithBonus(hashWithLotteryValue(new(big.Int).Add(twice, big.NewInt(1))), 200, 100_000) {
		t.Fatal("a bonus beyond the resolution eased the threshold further")
	}
}

// Every thousandth helps: half the bonus scales the threshold by 1.5.
func TestHalfTheBonusScalesTheThresholdByOneAndAHalf(t *testing.T) {
	limit := new(big.Int).Lsh(big.NewInt(1), 126)
	oneAndHalf := new(big.Int).Add(limit, new(big.Int).Rsh(limit, 1))
	if !validProofWithBonus(hashWithLotteryValue(oneAndHalf), 200, 500) {
		t.Fatal("half the bonus does not scale the threshold by 1.5")
	}
	if validProofWithBonus(hashWithLotteryValue(new(big.Int).Add(oneAndHalf, big.NewInt(1))), 200, 500) {
		t.Fatal("half the bonus scales the threshold by more than 1.5")
	}
	if validProofWithBonus(hashWithLotteryValue(oneAndHalf), 200, 499) {
		t.Fatal("one thousandth less still reaches 1.5")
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

// A ticket that loses the plain draw passes the precheck once the block
// embeds attestations - the precheck allows a block with attestations the
// full bonus (stage 3E section 1.5) - and only then.
func TestCheckLotteryCountsTheEmbeddedAttestations(t *testing.T) {
	withAttestationsEnabled(t)
	k, parent := headerTestSetup(t)
	bl := signedTestBlock(t, k, 10, parent, common.Hash{})
	bl.BaseBlock.BaseHeader.Difficulty = 1000
	del := bl.GetHeader().DelegatedAccount
	found := false
	for s := parent.GetBlockTimeStamp() + 1; s < parent.GetBlockTimeStamp()+5000; s++ {
		ticket := lotteryHash(NonceMessage(s, del, parent, 10))
		if !validProof(ticket, 1000) && validProofWithBonus(ticket, 1000, common.AttestationBonusResolution) {
			bl.BaseBlock.BlockTimeStamp = s
			found = true
			break
		}
	}
	if !found {
		t.Skip("no second in range whose ticket only the bonus makes win")
	}
	without := resealTestBlock(t, k, bl)
	if CheckLottery(without, parent) == nil {
		t.Fatal("a losing ticket won without attestations")
	}
	bl.BaseBlock.Attestations = [][]byte{attestationFor(t, k, 5, 10, parent.BlockHash)}
	with := resealTestBlock(t, k, bl)
	if err := CheckLottery(with, parent); err != nil {
		t.Fatalf("the embedded attestation did not ease the precheck's threshold: %v", err)
	}
	if CheckLotteryWeighted(with, parent, 0) == nil {
		t.Fatal("the same block won with no bonus")
	}
}

// WinningSecond, told the bonus of the producer's candidate, offers a second
// that only that bonus makes win.
func TestWinningSecondCountsTheBonusHeld(t *testing.T) {
	withAttestationsEnabled(t)
	_, parent := headerTestSetup(t)
	parent.BaseBlock.BaseHeader.Difficulty = 1000
	del := common.GetDelegatedAccountAddress(1)
	pts := parent.GetBlockTimeStamp()
	for s := pts + 1; s < pts+5000; s++ {
		d := AdjustDifficulty(1000, s-pts)
		ticket := lotteryHash(NonceMessage(s, del, parent, 10))
		if validProof(ticket, d) || !validProofWithBonus(ticket, d, 1000) {
			continue
		}
		if _, _, ok := WinningSecond(parent, del, 10, s, s, 0); ok {
			t.Fatal("a second that loses the plain draw was offered without a bonus")
		}
		if ts, diff, ok := WinningSecond(parent, del, 10, s, s, 1000); !ok || ts != s || diff != d {
			t.Fatal("WinningSecond does not count the bonus the producer holds")
		}
		return
	}
	t.Skip("no second in range whose ticket only the bonus makes win")
}
