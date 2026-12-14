package common

import (
	"encoding/binary"
	"fmt"
	"strings"

	"github.com/qwid-org/qwid-node/internal/networkprofile"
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
const ConsensusRulesV2 = networkprofile.ConsensusRules

func SupportsConsensusRules(rules string) bool {
	return rules == ConsensusRulesV2 || (AddressLength == 20 && rules == "")
}

const MinAttesterStakeV2 int64 = 100_000_000_000

var ConsensusRules string

// ProtocolVersion is bumped by hand with a consensus rule change that no
// listed value captures.
const ProtocolVersion = "3F-4"

// EVMRules names the EVM rules in force; bumped by hand with any change under
// params/ or core/evm (stage 3E: EIP-3860 initcode limit, EIP-6780
// SELFDESTRUCT, the 3E MODEXP pricing of section 13 in place of EIP-2565, and
// ECRECOVER failing, section 14; EVM-12: the four bn256 fixes of go-ethereum
// v1.17.11 - twistPoint.Neg, gfP12.MulScalar (cloudflare and google) and the
// arm64 multiplication's registers - with equal precompile results; this tree
// keeps cloudflare on amd64/arm64, where geth now uses gnark).
const EVMRules = "merge+berlin-acl+eip3860+eip6780+modexp-3e+ecrecover-fails+bn256-geth-1.17.11"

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
