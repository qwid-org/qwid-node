package common

import (
	"encoding/binary"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
)

// Protocol constants in the genesis digest (stage 3E section 11, DOCS-03).
// The binary's compiled consensus values form a canonical list of
// "<name>=<value>" lines whose digest enters GenesisConfigDigest, so two
// builds that would judge blocks differently derive different ChainTags and
// never connect. The list itself is assembled in package genesis
// (genesis.ProtocolConstants): it reads params, core/evm and blocks, which
// import common, so common cannot. Here: the two hand-bumped values and the
// digest formula.

// ConsensusRules is set from the signed genesis before block processing.
const ConsensusRulesV2 = "v2"
const MinAttesterStakeV2 int64 = 100_000_000_000

var ConsensusRules string

// consensusRulesKnown: this process learned its chain's rule set - from the
// signed genesis (the node, offline tools) or from its node's ENCR answer
// (wallets). The zero ConsensusRules is the legacy set, so a process that
// never learned it would be guessing (KEYS-12 under v2 derives recovery
// commitments differently).
var consensusRulesKnown atomic.Bool

// SetConsensusRules installs the chain's rule set ("" legacy, ConsensusRulesV2)
// and marks it known; any other value is refused and changes nothing.
func SetConsensusRules(rules string) error {
	if rules != "" && rules != ConsensusRulesV2 {
		return fmt.Errorf("unknown consensus_rules %q", rules)
	}
	ConsensusRules = rules
	consensusRulesKnown.Store(true)
	return nil
}

// ConsensusRulesKnown reports whether SetConsensusRules ran since the last
// answer that did not say (ApplyChainParams of a node from before KEYS-12).
func ConsensusRulesKnown() bool { return consensusRulesKnown.Load() }

// SetConsensusRulesForTest runs one test under rules ("" legacy,
// ConsensusRulesV2), known, and restores the previous rule set and its known
// state when the test ends. Tests that change it must not run in parallel.
func SetConsensusRulesForTest(t testing.TB, rules string) {
	t.Helper()
	saved, known := ConsensusRules, consensusRulesKnown.Load()
	if err := SetConsensusRules(rules); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ConsensusRules = saved; consensusRulesKnown.Store(known) })
}

// ClearConsensusRulesForTest leaves the rule set unknown for one test (to
// check that a wallet path refuses without it) and restores it afterwards.
func ClearConsensusRulesForTest(t testing.TB) {
	t.Helper()
	known := consensusRulesKnown.Load()
	consensusRulesKnown.Store(false)
	t.Cleanup(func() { consensusRulesKnown.Store(known) })
}

// ConsensusRulesBytes is the rule set as the node's ENCR answer carries it,
// length-prefixed after the chain parameters (ApplyChainParams): an empty
// string is the legacy set, sent explicitly - an absent field means unknown.
func ConsensusRulesBytes() []byte { return BytesToLenAndBytes([]byte(ConsensusRules)) }

// ProtocolVersion is bumped by hand with a consensus rule change that no
// listed value captures.
const ProtocolVersion = "3F-2"

// EVMRules names the EVM rules in force; bumped by hand with any change under
// params/ or core/evm (stage 3E: EIP-3860 initcode limit, EIP-6780
// SELFDESTRUCT, the 3E MODEXP pricing of section 13 in place of EIP-2565, and
// ECRECOVER failing, section 14).
const EVMRules = "merge+berlin-acl+eip3860+eip6780+modexp-3e+ecrecover-fails"

// ProtocolConstantsKind is the domain of the protocol-constants digest.
const ProtocolConstantsKind = "QWID-protocol-v1"

// ProtocolConstantsDigestOf is
//
//	H( LB("QWID-protocol-v1") || u32BE(n) || LB(line_1) || ... || LB(line_n) )
//
// of a canonical list: lines "<name>=<value>" of printable ASCII, a non-empty
// name, sorted bytewise - as whole lines and by name alike -, no name twice.
// Anything else is refused - one list has exactly one spelling.
func ProtocolConstantsDigestOf(lines []string) ([32]byte, error) {
	return CanonicalListDigest(ProtocolConstantsKind, lines)
}

// CanonicalListDigest is H( LB(kind) || u32BE(n) || LB(line_1) || ... ||
// LB(line_n) ) of a canonical "<name>=<value>" list (the rules of
// ProtocolConstantsDigestOf); the EVM gas schedule (QWID-evm-gas-v1) uses it
// too.
func CanonicalListDigest(kind string, lines []string) ([32]byte, error) {
	var out [32]byte
	b := BytesToLenAndBytes([]byte(kind))
	var n [4]byte
	binary.BigEndian.PutUint32(n[:], uint32(len(lines)))
	b = append(b, n[:]...)
	prev := ""
	for i, l := range lines {
		name, _, ok := strings.Cut(l, "=")
		if !ok || name == "" {
			return out, fmt.Errorf("protocol constant %q is not name=value", l)
		}
		for j := 0; j < len(l); j++ {
			if l[j] < 0x20 || l[j] > 0x7e {
				return out, fmt.Errorf("protocol constant %q holds byte %#x: printable ASCII only", l, l[j])
			}
		}
		if i > 0 {
			prevName, _, _ := strings.Cut(prev, "=")
			if prevName == name {
				return out, fmt.Errorf("protocol constant %s named twice", name)
			}
			// Sorted as whole lines AND by name: the two orders differ only
			// when one name is a prefix of the other followed by a byte
			// below '=' ("A0=" < "A="), and such a pair is refused, so every
			// implementation sorts the list one way.
			if prev >= l || prevName >= name {
				return out, fmt.Errorf("protocol constants not sorted by line and by name: %q before %q", prev, l)
			}
		}
		prev = l
		b = append(b, BytesToLenAndBytes([]byte(l))...)
	}
	h, err := CalcHashToByte(b)
	if err != nil {
		return out, err
	}
	if len(h) != len(out) {
		return out, fmt.Errorf("protocol constants digest is %d bytes, want 32", len(h))
	}
	copy(out[:], h)
	return out, nil
}
