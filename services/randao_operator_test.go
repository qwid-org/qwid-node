package services

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/wallet"
)

// Stage 2C (GOV-03): the RANDAO commitment is the delegated account's state,
// the seed is derived from the producing wallet. The producer finds its own
// commitment state in the account through a handover:
//
//	(b) the old operator's last block opens the commitment it made;
//	(a) after the promotion (which clears it) the new operator's first block
//	    reveals nothing and commits with its own seed;
//	(c) its next block opens that commitment;
//	(d) a lapsed commitment is not revealed.
//
// The commitment survives a restart or rewind as state (snapshot encoding).
func TestRandaoForBlockOfAcrossAHandover(t *testing.T) {
	common.SetChainTagForTest(t, [32]byte{0x7E, 0x57, 'h'})
	saved := account.StakingAccounts
	t.Cleanup(func() { account.StakingAccounts = saved })
	for i := range account.StakingAccounts {
		account.StakingAccounts[i] = account.StakingAccountsType{AllStakingAccounts: map[[common.AddressLength]byte]account.StakingAccount{}}
	}
	oldOp := wallet.NewTestRecoveryWallet(bytes.Repeat([]byte{1}, 64), nil)
	newOp := wallet.NewTestRecoveryWallet(bytes.Repeat([]byte{2}, 64), nil)
	seed := func(w *wallet.Wallet, h int64) []byte {
		t.Helper()
		s, err := w.RandaoSeed(h)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	commitOf := func(w *wallet.Wallet, h int64) {
		t.Helper()
		var c [common.HashLength]byte
		copy(c[:], blocks.RandaoCommitment(seed(w, h)).GetBytes())
		if err := account.SetRandCommit(1, c, h); err != nil {
			t.Fatal(err)
		}
	}
	parent := blocks.Block{}

	// (b) The old operator committed in block 99; its last block, 100, opens it.
	commitOf(oldOp, 99)
	reveal, commit, _, _, err := randaoForBlockOf(oldOp, 1, parent, 100)
	if err != nil || !bytes.Equal(reveal, seed(oldOp, 99)) {
		t.Fatalf("the old operator's last block: reveal %x err %v", reveal, err)
	}
	if commit != blocks.RandaoCommitment(seed(oldOp, 100)) {
		t.Fatal("the old operator's last block does not commit to its next seed")
	}
	// Restart: the commitment is state; the decoded account gives the same.
	account.StakingRWMutex.Lock()
	enc := account.StakingAccounts[1].Marshal()
	account.StakingAccounts[1] = account.StakingAccountsType{}
	err = account.StakingAccounts[1].Unmarshal(enc)
	account.StakingRWMutex.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if again, _, _, _, err := randaoForBlockOf(oldOp, 1, parent, 100); err != nil || !bytes.Equal(again, reveal) {
		t.Fatalf("after a restart: reveal %x err %v", again, err)
	}
	// The new operator cannot open it - which is why the promotion clears it.
	if _, _, _, _, err := randaoForBlockOf(newOp, 1, parent, 100); err == nil {
		t.Fatal("the new operator opened its predecessor's commitment")
	}
	// Block 100 applied, then the promotion at its end clears it.
	commitOf(oldOp, 100)
	account.ClearRandCommit(1)

	// (a) The new operator's first block, 101: no reveal, its own commitment.
	reveal, commit, _, _, err = randaoForBlockOf(newOp, 1, parent, 101)
	if err != nil || reveal != nil {
		t.Fatalf("the first block after the promotion: reveal %x err %v", reveal, err)
	}
	if commit != blocks.RandaoCommitment(seed(newOp, 101)) {
		t.Fatal("the first block after the promotion does not commit to the new operator's seed")
	}
	commitOf(newOp, 101)

	// (c) Its next block opens it.
	if reveal, _, _, _, err := randaoForBlockOf(newOp, 1, parent, 140); err != nil || !bytes.Equal(reveal, seed(newOp, 101)) {
		t.Fatalf("a reveal due from the same operator: reveal %x err %v", reveal, err)
	}
	// (d) Past the expiry nothing is revealed.
	if reveal, _, _, _, err := randaoForBlockOf(newOp, 1, parent, 101+common.RandaoCommitExpiry+1); err != nil || reveal != nil {
		t.Fatalf("a lapsed commitment: reveal %x err %v", reveal, err)
	}
}
