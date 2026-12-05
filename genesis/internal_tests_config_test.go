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

// Audit 2026-12-04 H3: 255 slots, so that at most 254 non-producer delegated
// ids can never mint more than the block reward.
func TestInternalTestsGenesisHasAllAttestationSlots(t *testing.T) {
	b, err := os.ReadFile("config/genesis_internal_tests.json")
	if err != nil {
		t.Fatal(err)
	}
	var g Genesis
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	if g.AttestationSlots != 255 {
		t.Fatalf("attestation_slots = %d, want 255", g.AttestationSlots)
	}
}
