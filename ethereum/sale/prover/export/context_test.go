package main

import (
	"bytes"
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
