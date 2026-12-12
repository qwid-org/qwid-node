package main

import (
	"bytes"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/genesis"
)

// TestTagPrintsProtocolDigest (stage 3E section 11): `genesisTool tag
// -genesis` prints the ChainTag and this binary's protocol digest for the
// config's rules (the v2 list for the consensus_rules v2 fixture, not the
// legacy one) - the tag depends on both, so operators comparing tags see
// which build and rules they ran.
func TestTagPrintsProtocolDigest(t *testing.T) {
	const fixture = "../../genesis/testdata/genesis-3e.json"
	var out bytes.Buffer
	if err := printFileTag(&out, fixture); err != nil {
		t.Fatal(err)
	}
	tag, err := genesis.ChainTagFromFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	g, err := genesis.DecodeConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	pd := g.ProtocolDigest()
	for _, want := range []string{"chain tag: " + hex.EncodeToString(tag[:]), "protocol digest: " + hex.EncodeToString(pd[:])} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output %q lacks %q", out.String(), want)
		}
	}
	// A config carrying a removed field is refused, not tagged.
	old := bytes.Replace(raw, []byte(`"chain_id": 23,`), []byte(`"chain_id": 23, "max_transactions_per_block": 5000,`), 1)
	p := filepath.Join(t.TempDir(), "old.json")
	if err := os.WriteFile(p, old, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := printFileTag(&out, p); err == nil || !strings.Contains(err.Error(), "max_transactions_per_block") {
		t.Fatalf("a config with a removed field: %v", err)
	}
	if _, err := chainTagOfBytes(old); err == nil {
		t.Fatal("chainTagOfBytes decoded a config with a removed field")
	}
}
