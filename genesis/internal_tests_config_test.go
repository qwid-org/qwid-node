package genesis

import (
	"encoding/json"
	"os"
	"testing"
)

// The shipped internal-tests genesis switches attestations on with parameters
// the node accepts (docs/SPEC_attestation_difficulty.md).
func TestInternalTestsGenesisHasValidAttestationParams(t *testing.T) {
	b, err := os.ReadFile("config/genesis_internal_tests.json")
	if err != nil {
		t.Fatal(err)
	}
	var g Genesis
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	if g.AttestationSlots == 0 {
		t.Fatal("genesis_internal_tests.json leaves attestations off")
	}
	if err := validateAttestationParams(g); err != nil {
		t.Fatal(err)
	}
}
