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
	ok := Genesis{AttestationSlots: 127, AttestationProducerPerMille: 900, MinStakingForAttester: 1_000_000_000}
	if err := validateAttestationParams(ok); err != nil {
		t.Fatalf("the spec's parameters were refused: %v", err)
	}
	for name, mod := range map[string]func(*Genesis){
		"slots above 255":          func(g *Genesis) { g.AttestationSlots = 256 },
		"negative slots":           func(g *Genesis) { g.AttestationSlots = -1 },
		"producer share over 1000": func(g *Genesis) { g.AttestationProducerPerMille = 1001 },
		"no producer share":        func(g *Genesis) { g.AttestationProducerPerMille = 0 },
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
	saved := [3]int64{common.AttestationSlots, common.AttestationProducerPerMille, common.MinStakingForAttester}
	t.Cleanup(func() {
		common.AttestationSlots, common.AttestationProducerPerMille, common.MinStakingForAttester =
			saved[0], saved[1], saved[2]
	})
	applyAttestationParams(Genesis{AttestationSlots: 100, AttestationProducerPerMille: 800, MinStakingForAttester: 7})
	if common.AttestationSlots != 100 || common.AttestationProducerPerMille != 800 ||
		common.MinStakingForAttester != 7 {
		t.Fatal("the genesis attestation parameters were not applied")
	}
	applyAttestationParams(Genesis{})
	if common.AttestationsEnabled() {
		t.Fatal("a genesis without attestation_slots left attestations on")
	}
}

func TestConsensusRulesSelectNetwork(t *testing.T) {
	legacy := Genesis{}
	upgraded := Genesis{ConsensusRules: common.ConsensusRulesV2}
	if legacy.ProtocolDigest() == upgraded.ProtocolDigest() {
		t.Fatal("identical protocol digests")
	}
	a, err := ChainTagOf(legacy)
	if err != nil {
		t.Fatal(err)
	}
	b, err := ChainTagOf(upgraded)
	if err != nil || a == b {
		t.Fatalf("v2 chain tag %x: %v", b, err)
	}
	if _, err := ChainTagOf(Genesis{ConsensusRules: "unknown"}); err == nil {
		t.Fatal("accepted unknown rules")
	}
}
