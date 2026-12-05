package oracles

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// AUD-M10: after a rewind to 98 the next block's nonces are for height 99.
// An attestation from the abandoned branch at height 100 must not survive:
// the store keeps one entry per account and only a strictly newer height
// replaced it, so the stale entry refused the replacement for 100 that the
// new branch's nonces bring once the chain is back at 99.
func TestM10DropAttestationsAboveLetsTheReplacementIn(t *testing.T) {
	resetAttestations(t)
	a5, a6 := common.GetDelegatedAccountAddress(5), common.GetDelegatedAccountAddress(6)
	if err := SaveAttestation(a5, 100, []byte{5, 0xAB}); err != nil { // abandoned branch
		t.Fatal(err)
	}
	if err := SaveAttestation(a6, 99, []byte{6, 99}); err != nil { // built on the kept tip 98
		t.Fatal(err)
	}
	DropAttestationsAbove(99) // rewound to 98: keep tip+1
	if got := GenerateAttestations(99); len(got) != 1 || !bytes.Equal(got[0], []byte{6, 99}) {
		t.Fatalf("the attestation for tip+1 was dropped: %v", got)
	}
	if got := GenerateAttestations(100); len(got) != 0 {
		t.Fatalf("an abandoned-branch attestation survived the rewind: %v", got)
	}
	if err := SaveAttestation(a5, 100, []byte{5, 0xCD}); err != nil { // the replacement
		t.Fatal(err)
	}
	if got := GenerateAttestations(100); len(got) != 1 || !bytes.Equal(got[0], []byte{5, 0xCD}) {
		t.Fatalf("GenerateAttestations(100) = %v, want the replacement [[5 205]]", got)
	}
}
