package main

import (
	"bytes"
	"errors"
	"github.com/qwid-org/qwid-node/account"
	"github.com/stretchr/testify/require"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
)

// A block of a chain with attestation slots does not decode while the tool
// runs on the compiled defaults (final review I1: every height failed and the
// range mode exited 0); once the genesis parameters are applied it does.
func TestGenesisParamsLetAttestationBlocksDecode(t *testing.T) {
	oldSlots, oldSupply := common.AttestationSlots, common.MaxTotalSupply
	defer func() { common.AttestationSlots, common.MaxTotalSupply = oldSlots, oldSupply }()

	common.AttestationSlots = 254
	sig, err := common.GetSignatureFromBytes([]byte{0, 1, 2, 3}, common.EmptyAddress())
	if err != nil {
		t.Fatal(err)
	}
	bl := blocks.Block{}
	bl.BaseBlock.BaseHeader = blocks.BaseHeader{Difficulty: 820, Height: 42,
		Encryption1: []byte{}, Encryption2: []byte{}, SignatureMessage: []byte{1, 2, 3}, Signature: sig}
	bl.BaseBlock.Attestations = [][]byte{{1, 2, 3}, {4, 5}}
	raw := bl.GetBytes()

	common.AttestationSlots = 0
	if _, err := (blocks.Block{}).GetFromBytes(raw); err == nil {
		t.Fatal("precondition: a block with attestations decoded without the attestation parameters")
	}

	path := filepath.Join(t.TempDir(), "genesis.json")
	cfg := `{"max_total_supply": 2300000000000000, "attestation_slots": 254}`
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := loadChainParams(path); err != nil {
		t.Fatal(err)
	}
	got, err := (blocks.Block{}).GetFromBytes(raw)
	if err != nil {
		t.Fatalf("the block does not decode after the genesis parameters were applied: %v", err)
	}
	if !reflect.DeepEqual(got.BaseBlock.Attestations, bl.BaseBlock.Attestations) {
		t.Fatalf("attestations decoded as %v", got.BaseBlock.Attestations)
	}
}

func TestMissingGenesisStopsTheTool(t *testing.T) {
	if err := loadChainParams(filepath.Join(t.TempDir(), "absent.json")); err == nil {
		t.Fatal("a missing genesis.json was accepted")
	}
}

// A height that cannot be read or decoded makes the run incomplete: exit 1.
// A broken invariant is a verdict, printed per height, not a failure to run.
func TestUnreadableHeightFailsTheRun(t *testing.T) {
	eval := func(h int64) (snapshot, error) {
		if h == 2 {
			return snapshot{}, errors.New("wrongly decompile block")
		}
		return snapshot{height: h, delta: h}, nil // heights 1 and 3 BAD
	}
	if failed := scanRange(1, 3, eval, io.Discard); failed != 1 {
		t.Fatalf("failed heights = %d, want 1", failed)
	}
	if exitStatus(1) != 1 {
		t.Fatal("an unreadable height exits 0")
	}
	ok := func(h int64) (snapshot, error) { return snapshot{height: h, delta: 5}, nil }
	if failed := scanRange(1, 3, ok, io.Discard); failed != 0 || exitStatus(failed) != 0 {
		t.Fatal("a run that read every height (verdicts BAD) does not exit 0")
	}
}

func TestCheckSupplyOverViewInputs(t *testing.T) {
	var out bytes.Buffer
	eval := func(h int64) (snapshot, error) {
		switch h {
		case 7:
			return snapshot{height: h}, nil
		case 15:
			return snapshot{height: h, delta: 3}, nil
		}
		return snapshot{}, errNotKept
	}
	page := func(prefix, after []byte, limit int) ([][]byte, error) {
		switch {
		case after == nil:
			return [][]byte{account.ViewInputsKey(7)}, nil
		case bytes.Equal(after, account.ViewInputsKey(7)):
			return [][]byte{account.ViewInputsKey(15)}, nil
		}
		return nil, nil
	}
	require.NoError(t, scanKept(20, page, eval, &out))
	require.Contains(t, out.String(), "first supply mismatch: h=15")
	require.Contains(t, out.String(), "heights 0..6: totals not kept")
	require.Contains(t, out.String(), "heights 8..14: totals not kept")
	out.Reset()
	require.Zero(t, scanRange(6, 7, eval, &out))
	require.Contains(t, out.String(), "not kept")
	fault := errors.New("read error")
	require.ErrorIs(t, scanKept(20, page, func(int64) (snapshot, error) { return snapshot{}, fault }, &out), fault)
}
