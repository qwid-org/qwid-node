package common

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
)

// TestProtocolConstantsDigestFormula (stage 3E section 11): the digest of a
// hand-built two-line list is H( LB("QWID-protocol-v1") || u32BE(n) ||
// LB(line_1) || LB(line_2) ), computed here from the primitives.
func TestProtocolConstantsDigestFormula(t *testing.T) {
	lines := []string{"A=1", "B=x,y"}
	got, err := ProtocolConstantsDigestOf(lines)
	if err != nil {
		t.Fatal(err)
	}
	var n [4]byte
	binary.BigEndian.PutUint32(n[:], 2)
	pre := BytesToLenAndBytes([]byte("QWID-protocol-v1"))
	pre = append(pre, n[:]...)
	pre = append(pre, BytesToLenAndBytes([]byte("A=1"))...)
	pre = append(pre, BytesToLenAndBytes([]byte("B=x,y"))...)
	want, err := CalcHashToByte(pre)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got[:], want) {
		t.Fatalf("digest %x, want H(LB(kind) || u32BE(n) || LB(lines)...) = %x", got, want)
	}
	if ProtocolConstantsKind != "QWID-protocol-v1" {
		t.Fatalf("kind %q", ProtocolConstantsKind)
	}
}

// TestProtocolConstantsDigestRefusesNonCanonicalLists: a list that is not
// sorted bytewise, names a constant twice, has a line without "=" or with a
// non-ASCII byte has no digest - two binaries could otherwise spell one list
// two ways.
func TestProtocolConstantsDigestRefusesNonCanonicalLists(t *testing.T) {
	for _, c := range []struct {
		name  string
		lines []string
	}{
		{"unsorted", []string{"B=1", "A=1"}},
		{"duplicate name", []string{"A=1", "A=2"}},
		{"no equals sign", []string{"A"}},
		{"empty name", []string{"=1"}},
		{"non-ASCII", []string{"A=é"}},
		{"control byte", []string{"A=1\n"}},
		// "A0=1" < "A=1" as lines ('0' < '='), but "A" < "A0" as names: the
		// two orders must agree, or two implementations sort differently.
		{"name order differs from line order", []string{"A0=1", "A=1"}},
	} {
		if _, err := ProtocolConstantsDigestOf(c.lines); err == nil {
			t.Errorf("%s: %q has a digest", c.name, c.lines)
		}
	}
	if _, err := ProtocolConstantsDigestOf([]string{"A=1", "AB=2", "B="}); err != nil {
		t.Errorf("a canonical list is refused: %v", err)
	}
}

// TestProtocolVersionAndEVMRules pins the two hand-bumped values of stage 3E
// (sections 11, 13 and 14: EIP-2565 pricing replaced by the 3E MODEXP rule,
// ECRECOVER fails).
func TestProtocolVersionAndEVMRules(t *testing.T) {
	if ProtocolVersion != "3G-3" {
		t.Errorf("ProtocolVersion %q", ProtocolVersion)
	}
	if EVMRules != "merge+berlin-acl+eip3860+eip6780+modexp-3e+ecrecover-fails+bn256-geth-1.17.11+dex-transfer-result" {
		t.Errorf("EVMRules %q", EVMRules)
	}
	if strings.Contains(EVMRules, "eip2565") {
		t.Error("EVMRules still names EIP-2565")
	}
}

// TestCompiledBlockAndPoolSizes (section 11, DOCS-01): the block, pool and
// block-gas sizes are compiled constants, the block gas its own value.
func TestCompiledBlockAndPoolSizes(t *testing.T) {
	const tx = MaxTransactionsPerBlock // compiles only for a constant
	const pool = MaxTransactionInPool
	const gas = MaxGasUsagePerBlock
	if tx != 5000 || pool != 50000 || gas != 150_000_000 {
		t.Fatalf("sizes %d %d %d", tx, pool, gas)
	}
}

// TestCanonicalListDigest: ProtocolConstantsDigestOf is the canonical-list
// digest under the kind "QWID-protocol-v1" (Task 11 fix round 1: the EVM gas
// schedule uses the same construction under its own kind).
func TestCanonicalListDigest(t *testing.T) {
	lines := []string{"A=1", "B=2"}
	a, err := ProtocolConstantsDigestOf(lines)
	if err != nil {
		t.Fatal(err)
	}
	b, err := CanonicalListDigest(ProtocolConstantsKind, lines)
	if err != nil || a != b {
		t.Fatalf("%x %x %v", a, b, err)
	}
	if c, _ := CanonicalListDigest("QWID-evm-gas-v1", lines); c == a {
		t.Fatal("the kind does not enter the digest")
	}
}
