package blocks

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// Audit 2026-12-04 H3. The attestation reward is split into
// AttestationSlots equal parts; a block with more attestations than slots
// would mint more than the reward R. Genesis carries 255 slots (at most 254
// delegated ids besides the producer's), and the block rules enforce the cap
// whatever the genesis says.

func TestH3MaximumAttestationsNeverMintMoreThanTheReward(t *testing.T) {
	saved := common.AttestationSlots
	t.Cleanup(func() { common.AttestationSlots = saved })
	common.AttestationSlots = 255
	for _, r := range []int64{1, 7, 1_000, 999_999, 5_000_000_000, account.GetReward(1_000_000_000_000)} {
		if got := MintedReward(r, 254); got > r {
			t.Fatalf("reward %d: 254 attestations mint %d, more than the reward", r, got)
		}
		if got := MintedReward(r, 255); got > r {
			t.Fatalf("reward %d: 255 attestations mint %d, more than the reward", r, got)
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

func TestH3ProducerSelectsOnlyTheSlots(t *testing.T) {
	logger.InitLogger()
	withAttestationsEnabled(t)
	k := registeredStageBKey(t)
	initTestStaking()
	for _, id := range []int{5, 6} {
		if err := account.Stake(k.addr.GetBytes(), common.MinStakingForAttester, 40, 2, id, true, 0, 0); err != nil {
			t.Fatal(err)
		}
	}
	account.RecordTouchedOperatorCandidates(40)
	parent := parentAt(t, 99)
	parent.BlockHash = common.Hash{0x11}
	atts := [][]byte{attestationFor(t, k, 5, 100, parent.BlockHash), attestationFor(t, k, 6, 100, parent.BlockHash)}
	if got := AuthorizedAttestations(atts, parent, 100, 1); len(got) != 2 {
		t.Fatalf("control: with 127 slots the filter kept %d of 2", len(got))
	}
	common.AttestationSlots = 1
	if got := AuthorizedAttestations(atts, parent, 100, 1); len(got) != 1 {
		t.Fatalf("with 1 slot the filter kept %d attestations, want 1", len(got))
	}
}
