package genesis

import (
	"encoding/hex"
	"slices"
	"strings"
	"testing"
)

// KEYS-12 applies under both rule sets: its window W and the recovery
// commitment's domain are base protocol constants, so the legacy and the v2
// list both carry them and both digests differ from protocol 3F-2's - every
// configuration, legacy ones included, needs a new signed genesis.
func TestKeys12ConstantsInBothRuleSets(t *testing.T) {
	legacy, ld := buildProtocolConstants(protocolConstantTable())
	v2, vd := buildProtocolConstants(protocolConstantsV2())
	for name, list := range map[string][]string{"legacy": legacy, "v2": v2} {
		if !slices.Contains(list, "RecoveryBindWindowBlocks=231") {
			t.Errorf("%s protocol constants lack RecoveryBindWindowBlocks=231", name)
		}
		i := slices.IndexFunc(list, func(l string) bool { return strings.HasPrefix(l, "SigningDomains=") })
		if i < 0 || !slices.Contains(strings.Split(strings.TrimPrefix(list[i], "SigningDomains="), ","), "qwid-recovery-commit-v2") {
			t.Errorf("%s SigningDomains line lacks qwid-recovery-commit-v2", name)
		}
	}
	if ld != ProtocolConstantsDigest() || ld == vd {
		t.Fatal("the legacy digest is not the compiled one, or equals v2's")
	}
	if hex.EncodeToString(ld[:]) == previousProtocolDigestHex {
		t.Fatal("the legacy digest is still protocol 3F-2's")
	}
}
