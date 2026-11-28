package oracles

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

func resetAttestations(t *testing.T) {
	t.Helper()
	attestationsRWMutex.Lock()
	saved := attestations
	attestations = map[uint8]oracleProof{}
	attestationsRWMutex.Unlock()
	t.Cleanup(func() {
		attestationsRWMutex.Lock()
		attestations = saved
		attestationsRWMutex.Unlock()
	})
}

// The store keeps one attestation per delegated account - the first one for
// the newest height, like the oracle proofs - and hands out exactly those of
// the height asked for, in ascending account order.
func TestAttestationStore(t *testing.T) {
	resetAttestations(t)
	a5, a3 := common.GetDelegatedAccountAddress(5), common.GetDelegatedAccountAddress(3)
	if err := SaveAttestation(a5, 10, []byte{5, 10}); err != nil {
		t.Fatal(err)
	}
	if err := SaveAttestation(a5, 10, []byte{5, 99}); err != nil { // same height again
		t.Fatal(err)
	}
	if err := SaveAttestation(a3, 10, []byte{3, 10}); err != nil {
		t.Fatal(err)
	}
	got := GenerateAttestations(10)
	if len(got) != 2 || !bytes.Equal(got[0], []byte{3, 10}) || !bytes.Equal(got[1], []byte{5, 10}) {
		t.Fatalf("GenerateAttestations(10) = %v, want [[3 10] [5 10]]", got)
	}
	if len(GenerateAttestations(11)) != 0 {
		t.Fatal("attestations for height 10 were offered for height 11")
	}
	if err := SaveAttestation(a5, 11, []byte{5, 11}); err != nil {
		t.Fatal(err)
	}
	if got := GenerateAttestations(11); len(got) != 1 || !bytes.Equal(got[0], []byte{5, 11}) {
		t.Fatalf("GenerateAttestations(11) = %v, want [[5 11]]", got)
	}
	if err := SaveAttestation(common.GetDelegatedAccountAddress(0), 11, []byte{0}); err == nil {
		t.Fatal("an attestation for delegated account 0 was stored")
	}
}
