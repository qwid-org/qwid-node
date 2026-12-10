package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/oracles"
)

// AUD-M10: after a rewind the producer embeds the replacement attestation
// for the height, not the abandoned branch's entry it would discard.
func TestM10ProducerUsesTheReplacementAttestationAfterARewind(t *testing.T) {
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	withAttestationsEnabled(t)
	k := primaryOnlyStageBKey(t) // its single-signed attestation counts (stage 3E)
	initTestStaking()
	if err := account.Stake(k.addr.ByteValue, 5, common.MinStakingForAttester, 40, 2, true); err != nil {
		t.Fatal(err)
	}
	account.RecordTouchedOperatorCandidates(40)
	oracles.DropAttestationsAbove(0)
	t.Cleanup(func() { oracles.DropAttestationsAbove(0) })
	a5 := common.GetDelegatedAccountAddress(5)

	abandoned := common.Hash{0x22}
	if err := oracles.SaveAttestation(a5, 100, attestationFor(t, k, 5, 100, abandoned)); err != nil {
		t.Fatal(err)
	}
	oracles.DropAttestationsAbove(99) // rewound to 98
	parent := parentAt(t, 99)         // the new branch's block 99
	parent.BlockHash = common.Hash{0x11}
	if err := oracles.SaveAttestation(a5, 100, attestationFor(t, k, 5, 100, parent.BlockHash)); err != nil {
		t.Fatal(err)
	}
	if got := AuthorizedAttestations(account.LiveView(100), oracles.GenerateAttestations(100), parent, 100, 1, parent.GetHeader().Encryption1, parent.GetHeader().Encryption2); len(got) != 1 {
		t.Fatalf("the producer embeds %d attestations, want the replacement", len(got))
	}
}
