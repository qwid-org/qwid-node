package blocks

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// Audit 2026-12-15 (consensus): an operator-intent stake is judged under the
// scheme names of the block's parent. A staker whose secondary key is of the
// scheme the spare slot ran BEFORE a replacement is no operator under the
// new one, though the key is still listed in the secondary slot.
func TestOperatorStakeNeedsKeysOfTheParentsSchemes(t *testing.T) {
	k, _ := stakingFixture(t)
	spare := secondaryKey(t)
	if err := registerPubKey(enclosed(t, spare, k.addr, false), 50, 0, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	tx := stakeTx(t, k, 1, common.MinStakingUser, 1)
	tx.TxData.OptData = []byte{1} // intends to operate
	k.sign(t, &tx)
	bal := 5 * common.MinStakingUser

	if err := stakingRefusalUnder(tx, 0, bal, 100, common.SigName(), common.SigName2()); err != nil {
		t.Fatalf("both keys of the parent's schemes: %v", err)
	}
	// The parent runs another spare: the listed secondary key is not of it.
	err := stakingRefusalUnder(tx, 0, bal, 100, common.SigName(), "SPHINCS+-SHAKE-128s-simple")
	if err == nil || !strings.Contains(err.Error(), "operator must have both") {
		t.Fatalf("a spare key of the replaced scheme counted: %v", err)
	}
	// And the primary likewise.
	if err := stakingRefusalUnder(tx, 0, bal, 100, "ML-DSA-44", common.SigName2()); err == nil {
		t.Fatal("a primary key of another scheme counted")
	}
}
