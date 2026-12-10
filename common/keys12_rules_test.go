package common

import (
	"bytes"
	"testing"
)

// KEYS-12 is a consensus_rules v2 rule: a legacy chain keeps dev's
// commitment, H160(LB("qwid-recovery-commit") || LB(S)); v2 derives it from
// the bind's tag. The two never agree, so a wallet must know which one its
// chain runs.
func TestRecoveryCommitmentFollowsConsensusRules(t *testing.T) {
	s := secretOf(1)
	tag, _ := RecoveryTag(s)
	SetConsensusRulesForTest(t, "")
	legacy, err := RecoveryCommitment(s)
	if err != nil {
		t.Fatal(err)
	}
	if want, _ := recoveryHash(20, "qwid-recovery-commit", s); !bytes.Equal(legacy.GetBytes(), want) {
		t.Fatal("a legacy commitment is not H160(LB(qwid-recovery-commit) || LB(S))")
	}
	SetConsensusRulesForTest(t, ConsensusRulesV2)
	v2, err := RecoveryCommitment(s)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != RecoveryCommitmentOfTag(tag) || v2 == legacy {
		t.Fatal("a v2 commitment is not the one of its tag, or equals the legacy one")
	}
	for _, d := range HashDomains() {
		if d == "qwid-recovery-commit-v2" {
			t.Fatal("the v2 commitment domain is in the legacy domain list")
		}
	}
	if HashDomainsV2()[0] != "qwid-recovery-commit-v2" {
		t.Fatal("HashDomainsV2 lost the v2 commitment domain")
	}
}

// The node's ENCR answer names the rule set after the chain parameters, the
// legacy one explicitly; a wallet that gets no such field - a node from
// before KEYS-12 - or an unknown value does not know it.
func TestChainParamsCarryConsensusRules(t *testing.T) {
	saved := [3]int64{AttestationSlots, AttestationProducerPerMille, MinStakingForAttester}
	t.Cleanup(func() {
		AttestationSlots, AttestationProducerPerMille, MinStakingForAttester = saved[0], saved[1], saved[2]
	})
	SetConsensusRulesForTest(t, ConsensusRulesV2)
	answer := append(ChainParamsBytes(), ConsensusRulesBytes()...)
	ClearConsensusRulesForTest(t)
	ConsensusRules = ""
	if err := ApplyChainParams(answer); err != nil || !ConsensusRulesKnown() || ConsensusRules != ConsensusRulesV2 {
		t.Fatalf("v2 not learned: %v, known %v, %q", err, ConsensusRulesKnown(), ConsensusRules)
	}
	SetConsensusRulesForTest(t, "")
	answer = append(ChainParamsBytes(), ConsensusRulesBytes()...)
	ConsensusRules = ConsensusRulesV2
	if err := ApplyChainParams(answer); err != nil || !ConsensusRulesKnown() || ConsensusRules != "" {
		t.Fatalf("legacy not learned: %v, known %v, %q", err, ConsensusRulesKnown(), ConsensusRules)
	}
	for name, a := range map[string][]byte{
		"no rule set":      ChainParamsBytes(),
		"no parameters":    nil,
		"unknown rule set": append(ChainParamsBytes(), BytesToLenAndBytes([]byte("v3"))...),
	} {
		SetConsensusRulesForTest(t, "")
		_ = ApplyChainParams(a)
		if ConsensusRulesKnown() {
			t.Fatalf("%s: the rule set counts as known", name)
		}
	}
}
