package services

import (
	"bytes"
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/wallet"
)

// Stage 2A (GENESIS-07): a producer whose RANDAO seed cannot be derived - the
// ChainTag unset - produces no block: it never commits to a zero or
// network-free seed. The failure is its own error, so the caller can log it
// at most once a minute instead of every second.
func TestRandaoForBlockRefusesWithoutTag(t *testing.T) {
	w := wallet.NewTestRecoveryWallet(bytes.Repeat([]byte{7}, 64), nil)
	common.ClearChainTagForTest(t)
	reveal, commit, mix, _, err := randaoForBlockOf(w, 1, blocks.Block{}, 10)
	if !errors.Is(err, ErrRandaoSeedUnavailable) || !errors.Is(err, common.ErrChainTagUnset) {
		t.Fatalf("err %v, want ErrRandaoSeedUnavailable wrapping ErrChainTagUnset", err)
	}
	if reveal != nil || commit != (common.Hash{}) || mix != (common.Hash{}) {
		t.Fatal("RANDAO fields returned with the error")
	}

	common.SetChainTagForTest(t, [32]byte{0x7E, 0x57, 's'})
	if _, commit, _, _, err := randaoForBlockOf(w, 1, blocks.Block{}, 10); err != nil || commit == (common.Hash{}) {
		t.Fatalf("with the tag: commit %x err %v", commit, err)
	}
}

func TestRandaoSeedFailureLoggedOnceAMinute(t *testing.T) {
	lastRandaoSeedLog.Store(0)
	if !shouldLogRandaoSeedFailure() {
		t.Fatal("the first failure was not logged")
	}
	if shouldLogRandaoSeedFailure() {
		t.Fatal("a second failure within the minute was logged")
	}
}
