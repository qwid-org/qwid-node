package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
)

// Audit 2026-12-15 B5 (consensus): a pause of the primary breaks slot 1 and
// voids every spare key the primary vouched for within a maturity period.
// The producer's own key was checked; the other validators' were not, so a
// third of the stake could pause right after a spare replacement, keep the
// only spare keys that outlive the pause and produce alone. The pause now
// needs operators of two thirds of the eligible stake to hold a key of the
// scheme that becomes active which the pause does not void.

// spareKeyed is an identity whose spare key was registered at height 100 on
// a signature of voucher's slot.
func spareKeyed(t *testing.T, marker byte, voucher byte) common.Address {
	t.Helper()
	id := testAddress(marker)
	if err := registerPubKey(enclosed(t, secondaryKey(t), id, false), 100, voucher, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestPrimaryPauseNeedsSurvivingSpareKeys(t *testing.T) {
	logger.InitLogger()
	primaryOnlyStageBKey(t) // fresh registry
	primary, spare := liveCfg(t)
	paused := encCfg(t, common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), true)

	ops := map[int]common.Address{
		1: spareKeyed(t, 1, pubkeys.Slot2), // vouched by another spare key: outlives the pause
		2: spareKeyed(t, 2, pubkeys.Slot1), // vouched by the primary: voided by its pause
		3: spareKeyed(t, 3, pubkeys.Slot1),
	}
	stakes := map[int]int64{}
	stakeAndOperator := func(id int) (int64, common.Address) { return stakes[id], ops[id] }
	quorum := func(blockHeight, total int64) error {
		parent := blockWithEnc(blockHeight-1, primary, spare)
		return checkPauseKeyQuorum(paused, parent, true, total, stakeAndOperator,
			operatorHasKeySurvivingBreak(blockHeight-1, blockHeight))
	}

	// Every operator has a spare key registered, but only a third of the
	// stake keeps one after the pause.
	stakes[1], stakes[2], stakes[3] = 34, 33, 33
	if err := quorum(102, 100); err == nil {
		t.Fatal("a pause leaving surviving spare keys with 34% of the stake was accepted")
	}
	// One unit below two thirds is refused, exactly two thirds passes.
	stakes[1], stakes[2], stakes[3] = 199, 51, 50
	if err := quorum(102, 300); err == nil {
		t.Fatal("199 of 300 was accepted, two thirds are 200")
	}
	stakes[1], stakes[2], stakes[3] = 200, 50, 50
	if err := quorum(102, 300); err != nil {
		t.Fatalf("exactly two thirds of the stake with surviving keys was refused: %v", err)
	}
	// A maturity period after the registrations the pause voids none of them.
	stakes[1], stakes[2], stakes[3] = 34, 33, 33
	if err := quorum(100+common.RecoveryCommitMaturityBlocks, 100); err != nil {
		t.Fatalf("the pause a maturity period later was refused: %v", err)
	}
	// Other changes are not this rule's: an un-pause of the primary.
	if err := checkPauseKeyQuorum(primary, blockWithEnc(101, paused, spare), true, 100, stakeAndOperator,
		operatorHasKeySurvivingBreak(101, 102)); err != nil {
		t.Fatalf("an un-pause was judged by the pause quorum: %v", err)
	}
	// Nothing staked: no pause.
	if err := quorum(102, 0); err == nil {
		t.Fatal("a pause with nothing staked was accepted")
	}
}
