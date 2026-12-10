package blocks

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// Audit 2026-12-04 H3. A block must never mint more than the reward R.
// Since stage 3E the attestation part S = R - Pp is paid pro rata to matured
// stake over all attester stake (floors), so even a full set of attestations
// mints at most R; the slots still cap how many one block carries (at most
// 254 delegated ids besides the producer's), and the block rules enforce the
// cap whatever the genesis says.

func TestH3MaximumAttestationsNeverMintMoreThanTheReward(t *testing.T) {
	logger.InitLogger()
	withAttestations3E(t)
	common.AttestationSlots = 255
	primaryOnlyStageBKey(t)
	k := countingAttester(t)
	initTestStaking()
	operate(t, testAddress(0x51), 1, common.MinStakingForNode, 40)
	parent := parentAt(t, 99)
	parent.BlockHash = common.Hash{0x11}
	atts := [][]byte{}
	for id := 2; id <= 255; id++ {
		operate(t, k.addr, id, common.MinStakingForAttester*int64(1+id%7), 40)
		atts = append(atts, attestationFor(t, k, uint8(id), 100, parent.BlockHash))
	}
	view := account.LiveView(100)
	for _, r := range []int64{1, 7, 1_000, 999_999, 5_000_000_000, account.GetReward(1_000_000_000_000)} {
		s, err := settle(view, atts, parent, r)
		if err != nil {
			t.Fatal(err)
		}
		if len(s.Payees) != 254 {
			t.Fatalf("reward %d: %d payees, want 254", r, len(s.Payees))
		}
		if s.Minted > r {
			t.Fatalf("reward %d: 254 attestations mint %d, more than the reward", r, s.Minted)
		}
	}
}

func TestH3AuthenticateAttestationsRefusesMoreThanTheSlots(t *testing.T) {
	logger.InitLogger()
	withAttestationsEnabled(t)
	common.AttestationSlots = 1
	k := registeredStageBKey(t)
	blk, parent := attestationBlock(t,
		attestationFor(t, k, 5, 100, common.Hash{0x11}),
		attestationFor(t, k, 6, 100, common.Hash{0x11}))
	err := AuthenticateAttestations(blk, parent, parent.GetHeader().Height)
	if err == nil || !strings.Contains(err.Error(), "slots") {
		t.Fatalf("2 attestations with 1 slot: err = %v, want a slots error", err)
	}
	blk.BaseBlock.Attestations = blk.BaseBlock.Attestations[:1]
	if err := AuthenticateAttestations(blk, parent, parent.GetHeader().Height); err != nil {
		t.Fatalf("control: one attestation with one slot was refused: %v", err)
	}
}

// The attester's attestations must count to be selected (stage 3E section
// 1.6): its identity holds only its primary key.
func TestH3ProducerSelectsOnlyTheSlots(t *testing.T) {
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	withAttestationsEnabled(t)
	k := primaryOnlyStageBKey(t)
	initTestStaking()
	for _, id := range []int{5, 6} {
		if err := account.Stake(k.addr.ByteValue, id, common.MinStakingForAttester*int64(id), 40, 2, true); err != nil {
			t.Fatal(err)
		}
	}
	account.RecordTouchedOperatorCandidates(40)
	parent := parentAt(t, 99)
	parent.BlockHash = common.Hash{0x11}
	atts := [][]byte{attestationFor(t, k, 5, 100, parent.BlockHash), attestationFor(t, k, 6, 100, parent.BlockHash)}
	if got := AuthorizedAttestations(account.LiveView(100), atts, parent, 100, 1, parent.GetHeader().Encryption1, parent.GetHeader().Encryption2); len(got) != 2 {
		t.Fatalf("control: with 127 slots the filter kept %d of 2", len(got))
	}
	common.AttestationSlots = 1
	if got := AuthorizedAttestations(account.LiveView(100), atts, parent, 100, 1, parent.GetHeader().Encryption1, parent.GetHeader().Encryption2); len(got) != 1 || string(got[0]) != string(atts[1]) {
		t.Fatalf("with 1 slot the filter kept %d attestations, want the heavier account 6's", len(got))
	}
}
