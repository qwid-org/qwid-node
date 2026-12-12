package genesis

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// fixture3E is the unsigned genesis test fixture of the stage-3E shape
// (testnet values, the shipped config's keys and allocations, empty
// signatures). The shipped config/genesis.json is the owner's SIGNED config
// of the same shape, which the owner signs again for each protocol version and
// each new genesis (docs/genesis-procedure.md). Tests that need a config use
// this fixture, a few read the shipped file only to check it, and no test or
// CI step edits it.
const fixture3E = "testdata/genesis-3e.json"

// The genesis fixture switches attestations on with parameters the node
// accepts.
func TestInternalTestsGenesisHasValidAttestationParams(t *testing.T) {
	b, err := os.ReadFile(fixture3E)
	if err != nil {
		t.Fatal(err)
	}
	var g Genesis
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	if g.AttestationSlots == 0 {
		t.Fatal("the genesis fixture leaves attestations off")
	}
	if err := validateAttestationParams(g); err != nil {
		t.Fatal(err)
	}
}

// Audit 2026-12-04 H3, stage 3E: the testnet's 254 slots - one for every
// delegated id besides the producer's. Pay is pro rata to stake, so no slot
// count makes a block mint more than its reward.
func TestInternalTestsGenesisHasAllAttestationSlots(t *testing.T) {
	b, err := os.ReadFile(fixture3E)
	if err != nil {
		t.Fatal(err)
	}
	var g Genesis
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	if g.AttestationSlots != 254 {
		t.Fatalf("attestation_slots = %d, want 254", g.AttestationSlots)
	}
}

// The fixture is of the stage-3E shape the owner signs: it decodes, its
// attestation parameters validate, consensus_rules v2, 254 slots, 900 per
// mille, an attester minimum of 1,000 QWD, difficulty 820, and it carries no
// attestation_bonus_denominator (the bonus is stake-weighted, its resolution
// fixed).
func TestFixtureIs3EShape(t *testing.T) {
	b, err := os.ReadFile(fixture3E)
	if err != nil {
		t.Fatal(err)
	}
	var g Genesis
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	if err := validateAttestationParams(g); err != nil {
		t.Fatal(err)
	}
	if g.ConsensusRules != common.ConsensusRulesV2 || g.AttestationSlots != 254 || g.AttestationProducerPerMille != 900 || g.MinStakingForAttester != 100_000_000_000 || g.Difficulty != 820 || g.BlockTimeInterval != 10 {
		t.Fatalf("fixture: consensus_rules %q, slots %d, per mille %d, attester minimum %d, difficulty %d, interval %v",
			g.ConsensusRules, g.AttestationSlots, g.AttestationProducerPerMille, g.MinStakingForAttester, g.Difficulty, g.BlockTimeInterval)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["attestation_bonus_denominator"]; ok {
		t.Fatal("the fixture carries attestation_bonus_denominator")
	}
	if string(raw["signature"]) != `""` {
		t.Fatal("the fixture is signed")
	}
}
