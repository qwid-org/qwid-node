package services

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/wallet"
)

// The producer's fields pass the consensus rule at every step: across the
// activation height, also from a commitment an older program made, through the
// waiting time and into the account's next periods. Each block is made by a
// wallet that remembers nothing.
func TestRandaoForBlockFollowsTheSeedChain(t *testing.T) {
	defer account.TakeWriterForTest()()
	common.SetChainTagForTest(t, [32]byte{0x7E, 0x57, 'c'})
	t.Cleanup(account.SnapshotStateForTest())
	withTempDB(t)
	blocks.InitStateDB()
	const from = 1000
	t.Cleanup(blocks.SetPolicyFeeActivationForTest(from))
	w := wallet.NewTestRecoveryWallet(bytes.Repeat([]byte{1}, 64), nil)
	var held [common.HashLength]byte
	since, steps := int64(0), map[blocks.RandaoStep]int{}
	for h := int64(from - 100); h < from+2*common.RandaoCommitExpiry+200; h += 37 {
		step := blocks.RandaoStepOf(1, since, h)
		reveal, commit, _, _, err := randaoForBlockOf(w, 1, blocks.Block{}, h)
		if err != nil {
			t.Fatalf("block %d, step %d: %v", h, step, err)
		}
		if err := blocks.RandaoRefusal(1, held, since, h, reveal, commit); err != nil {
			t.Fatalf("block %d, step %d: %v", h, step, err)
		}
		if h >= from {
			steps[step]++
		}
		copy(held[:], commit.GetBytes())
		if step == blocks.RandaoChoose || step == blocks.RandaoOpen {
			since = h
		}
		if err := account.SetRandCommit(1, held, since); err != nil {
			t.Fatal(err)
		}
	}
	if steps[blocks.RandaoOpen] != 1 || steps[blocks.RandaoChoose] < 2 || steps[blocks.RandaoWait] < 3 || steps[blocks.RandaoNext] < 300 {
		t.Fatalf("steps above the activation: %v", steps)
	}
	other := wallet.NewTestRecoveryWallet(bytes.Repeat([]byte{2}, 64), nil)
	if _, _, _, _, err := randaoForBlockOf(other, 1, blocks.Block{}, since+100); err == nil {
		t.Fatal("another wallet continues the chain")
	}
	free := blocks.RandaoFreeFrom(1, since)
	if reveal, _, _, _, err := randaoForBlockOf(other, 1, blocks.Block{}, free); err != nil || reveal != nil {
		t.Fatalf("another wallet cannot start at %d: %v", free, err)
	}
}
