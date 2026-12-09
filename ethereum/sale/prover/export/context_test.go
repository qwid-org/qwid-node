package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestGenesisContextMatchesRiscZeroFixture(t *testing.T) {
	const fixtures = "../header/tests/data"
	witness, err := os.ReadFile(filepath.Join(fixtures, "genesis.witness"))
	if err != nil {
		t.Fatal(err)
	}
	expected, err := os.ReadFile(filepath.Join(fixtures, "genesis.journal"))
	if err != nil {
		t.Fatal(err)
	}
	if len(witness) == 0 || witness[0] != 'G' {
		t.Fatal("wrong witness type")
	}
	dir := t.TempDir()
	input := filepath.Join(dir, "genesis.json")
	out := filepath.Join(dir, "context")
	if err := os.WriteFile(input, witness[1:], 0600); err != nil {
		t.Fatal(err)
	}
	if err := exportContext(input, out); err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct {
		path string
		want []byte
	}{{out, witness}, {out + ".go-journal", expected}} {
		got, err := os.ReadFile(check.path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, check.want) {
			t.Fatalf("Go genesis encoding or protocol constants diverged from fixture %s", check.path)
		}
	}
}

func TestExecutedGenesisCheckpoint(t *testing.T) {
	const fixtures = "../header/tests/data/"
	checkpoint, err := os.ReadFile(fixtures + "genesis-checkpoint.json")
	if err != nil {
		t.Fatal(err)
	}
	var h genesisCheckpoint
	if err := json.Unmarshal(checkpoint, &h); err != nil {
		t.Fatal(err)
	}
	signed, err := os.ReadFile(fixtures + "signed-genesis.journal")
	if err != nil {
		t.Fatal(err)
	}
	fields, ok := bytes.CutPrefix(signed, []byte("QWID/signed-genesis/v1"))
	if !ok || len(fields) != 5*32 {
		t.Fatal("invalid reference genesis journal")
	}
	if !bytes.Equal(h.Context[:], fields[96:128]) || !bytes.Equal(h.Hash[:], fields[128:]) {
		t.Fatal("checkpoint differs from signed genesis")
	}
	got, err := checkpointJournal([32]byte(fields[:32]), h)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(fixtures + "executed-genesis.journal")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("checkpoint journal %x, fixture %x", got, want)
	}
}
