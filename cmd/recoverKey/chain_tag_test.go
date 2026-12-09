package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/genesis"
)

// shippedGenesis is the unsigned stage-3E genesis test fixture: the shipped
// genesis/config/genesis.json is the owner's signed testnet config and is not
// read by the tests.
var shippedGenesis = filepath.Join("..", "..", "genesis", "testdata", "genesis-3e.json")

// Stage 2A: recoverKey takes the tag from its node; when no node answers, from
// genesis.json, and it says which source it used.
func TestRecoverKeyTagFromGenesisFileWhenNoNode(t *testing.T) {
	common.ClearChainTagForTest(t)
	want, err := genesis.ChainTagFromFile(shippedGenesis)
	if err != nil {
		t.Fatal(err)
	}
	noNode := func() error { return errors.New("network tag not known yet: node unreachable") }

	source, err := resolveChainTag(noNode, shippedGenesis)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(source, shippedGenesis) {
		t.Fatalf("source %q does not name the genesis file", source)
	}
	if got, err := common.ChainTag(); err != nil || got != want {
		t.Fatalf("process tag %x, %v; want %x", got, err, want)
	}
}

// The node's answer wins: genesis.json is not read at all.
func TestRecoverKeyTagFromNodeFirst(t *testing.T) {
	common.ClearChainTagForTest(t)
	nodeTag := [32]byte{0x0d, 0xe1}
	fromNode := func() error { return common.SetChainTag(nodeTag) }

	source, err := resolveChainTag(fromNode, filepath.Join(t.TempDir(), "missing.json"))
	if err != nil {
		t.Fatal(err)
	}
	if source != "node" {
		t.Fatalf("source %q", source)
	}
	if got, _ := common.ChainTag(); got != nodeTag {
		t.Fatalf("process tag %x", got)
	}
}

// Neither a node nor a readable genesis.json: an error naming both, no tag.
func TestRecoverKeyNoTagSource(t *testing.T) {
	common.ClearChainTagForTest(t)
	missing := filepath.Join(t.TempDir(), "missing.json")
	_, err := resolveChainTag(func() error { return errors.New("node unreachable") }, missing)
	if err == nil || !strings.Contains(err.Error(), "node unreachable") || !strings.Contains(err.Error(), missing) {
		t.Fatalf("got %v", err)
	}
	if _, err := common.ChainTag(); err == nil {
		t.Fatal("a tag was set")
	}
}
