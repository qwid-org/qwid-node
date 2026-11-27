package genesis

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// A genesis without the attestation fields marshals exactly as before, so its
// config digest - and the genesis hash peers compare - does not change.
func TestAttestationFieldsAreOmittedWhenUnset(t *testing.T) {
	b, err := json.Marshal(Genesis{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "attestation") {
		t.Fatalf("an unset genesis carries attestation fields: %s", b)
	}
}

func TestValidateAttestationParams(t *testing.T) {
	if err := validateAttestationParams(Genesis{}); err != nil {
		t.Fatalf("a genesis without attestations was refused: %v", err)
	}
	ok := Genesis{AttestationSlots: 127, AttestationProducerPerMille: 900, AttestationBonusDenominator: 254, MinStakingForAttester: 1_000_000_000}
	if err := validateAttestationParams(ok); err != nil {
		t.Fatalf("the spec's parameters were refused: %v", err)
	}
	for name, mod := range map[string]func(*Genesis){
		"slots above 255":          func(g *Genesis) { g.AttestationSlots = 256 },
		"negative slots":           func(g *Genesis) { g.AttestationSlots = -1 },
		"producer share over 1000": func(g *Genesis) { g.AttestationProducerPerMille = 1001 },
		"no producer share":        func(g *Genesis) { g.AttestationProducerPerMille = 0 },
		"zero denominator":         func(g *Genesis) { g.AttestationBonusDenominator = 0 },
		"zero attester minimum":    func(g *Genesis) { g.MinStakingForAttester = 0 },
	} {
		g := ok
		mod(&g)
		if err := validateAttestationParams(g); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestApplyAttestationParams(t *testing.T) {
	saved := [4]int64{common.AttestationSlots, common.AttestationProducerPerMille, common.AttestationBonusDenominator, common.MinStakingForAttester}
	t.Cleanup(func() {
		common.AttestationSlots, common.AttestationProducerPerMille, common.AttestationBonusDenominator, common.MinStakingForAttester =
			saved[0], saved[1], saved[2], saved[3]
	})
	applyAttestationParams(Genesis{AttestationSlots: 100, AttestationProducerPerMille: 800, AttestationBonusDenominator: 50, MinStakingForAttester: 7})
	if common.AttestationSlots != 100 || common.AttestationProducerPerMille != 800 ||
		common.AttestationBonusDenominator != 50 || common.MinStakingForAttester != 7 {
		t.Fatal("the genesis attestation parameters were not applied")
	}
	applyAttestationParams(Genesis{})
	if common.AttestationsEnabled() {
		t.Fatal("a genesis without attestation_slots left attestations on")
	}
}
