package serverrpc

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// ENCR carries, after the two encryption configs, the chain parameters a
// client needs to decode blocks (attestations).
func TestENCRCarriesTheChainParameters(t *testing.T) {
	logger.InitLogger()
	saved := common.AttestationSlots
	common.AttestationSlots = 127
	t.Cleanup(func() { common.AttestationSlots = saved })
	var reply []byte
	handleENCR([]byte("ENCR"), &reply)
	_, left, err := common.BytesWithLenToBytes(reply)
	if err != nil {
		t.Fatal(err)
	}
	_, left, err = common.BytesWithLenToBytes(left)
	if err != nil {
		t.Fatal(err)
	}
	common.AttestationSlots = 0
	if err := common.ApplyChainParams(left); err != nil {
		t.Fatal(err)
	}
	if common.AttestationSlots != 127 {
		t.Fatalf("a client learned attestation_slots = %d from ENCR, want 127", common.AttestationSlots)
	}
}

// ENCR names the chain's rule set after the chain parameters - the legacy
// one explicitly - so a wallet learns it before it derives a recovery
// commitment (KEYS-12).
func TestENCRCarriesTheConsensusRules(t *testing.T) {
	logger.InitLogger()
	for _, rules := range []string{"", common.ConsensusRulesV2} {
		common.SetConsensusRulesForTest(t, rules)
		var reply []byte
		handleENCR([]byte("ENCR"), &reply)
		_, left, _ := common.BytesWithLenToBytes(reply)
		_, left, _ = common.BytesWithLenToBytes(left)
		common.ClearConsensusRulesForTest(t)
		common.ConsensusRules = "unset"
		if err := common.ApplyChainParams(left); err != nil || !common.ConsensusRulesKnown() || common.ConsensusRules != rules {
			t.Fatalf("rules %q: a client learned %q (known %v): %v", rules, common.ConsensusRules, common.ConsensusRulesKnown(), err)
		}
	}
}
