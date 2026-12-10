package genesis

import (
	"slices"
	"strings"
	"testing"
)

// KEYS-12 is a consensus_rules v2 rule: its window W and the commitment's
// domain are v2 protocol constants only, so the legacy digest - and every
// legacy ChainTag, pinned by TestChainTagOfPinnedConfig and
// docs/chain-tag-vectors.md - is unchanged.
func TestKeys12ConstantsInV2ListOnly(t *testing.T) {
	legacy, ld := buildProtocolConstants(protocolConstantTable())
	v2, vd := buildProtocolConstants(protocolConstantsV2())
	for _, line := range []string{"RecoveryBindWindowBlocks=231", "SigningDomainsV2=qwid-recovery-commit-v2"} {
		if !slices.Contains(v2, line) {
			t.Errorf("v2 protocol constants lack %s", line)
		}
		if slices.Contains(legacy, line) {
			t.Errorf("legacy protocol constants carry %s", line)
		}
	}
	for _, line := range legacy {
		if strings.HasPrefix(line, "SigningDomains=") && strings.Contains(line, "qwid-recovery-commit-v2") {
			t.Error("the legacy SigningDomains line carries the v2 commitment domain")
		}
	}
	if ld != ProtocolConstantsDigest() || ld == vd {
		t.Fatal("the legacy digest is not the compiled one, or equals v2's")
	}
}
