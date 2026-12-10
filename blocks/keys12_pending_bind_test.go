package blocks

// Delta review M1 (keys12-dev): a bind whose tag opens the identity's
// still-pending commitment is not stored. It could never be revealed (it
// lies outside every window of the commitment once in force), and a stored
// copy would turn every later bind of the payload into a repeat, holding the
// owner's recovery for one to two expiry periods. The block takes the bind
// and its fee; it starts nothing.

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

// pendUntil makes c the owner's commitment pending until m, none in force.
func pendUntil(t *testing.T, f recoveryFixture, c common.Address, m int64) {
	t.Helper()
	acc := account.GetAccount(f.owner.addr.ByteValue, 0)
	acc.RecoveryCommit = [common.AddressLength]byte{}
	acc.RecoveryPendingCommit, acc.RecoveryPendingHeight = c.ByteValue, m-common.RecoveryCommitMaturityBlocks
	account.SetAccountForTest(acc)
	a := account.GetAccount(f.owner.addr.ByteValue, 0)
	if a.EffectiveRecoveryCommit(m-1) == c.ByteValue || a.EffectiveRecoveryCommit(m) != c.ByteValue {
		t.Fatal("setup: the commitment does not take force at m")
	}
}

// A bind stamped m-1 that a replacement block at m-1 includes while C is
// pending there (in force from m): the block check, the producer and
// application keep it and take its fee, nothing is stored and no epoch
// starts. The wallet's next copy, at m, is stored, starts C's epoch and its
// reveal applies.
func TestBindWhileCommitmentPendingNotStored(t *testing.T) {
	defer account.TakeWriterForTest()()

	f := newRecoveryFixture(t)
	c := commitOf(t, f.secret)
	m := int64(70000)
	pendUntil(t, f, c, m)
	payer := fundedPayer(t)
	atTip(t, m-1)
	bind := f.fixtureBindTx(t, payer, f.secret, f.newKey.addr, 1)
	if bind.Height != m-1 {
		t.Fatalf("setup: stamped %d", bind.Height)
	}
	before := account.GetAccount(payer.addr.ByteValue, 0).Balance
	kept, err := judgeBlock(t, m-1, bind)
	if err != nil || len(kept) != 1 {
		t.Fatalf("block m-1: check %v, kept %d", err, len(kept))
	}
	if after := account.GetAccount(payer.addr.ByteValue, 0).Balance; after >= before {
		t.Fatalf("the bind paid no fee: balance %d -> %d", before, after)
	}
	tag, _ := common.RecoveryTag(f.secret)
	payload, _ := common.RecoveryPayload(f.owner.addr, f.newKey.addr, f.next, f.secret)
	if b, ok := account.GetRecoveryBind(common.RecoveryBindKey(f.owner.addr, tag, payload)); ok {
		t.Fatalf("a bind of the pending commitment was stored at %d", b.Height)
	}
	if _, h := epochOf(f.owner.addr); h != 0 {
		t.Fatalf("a bind of the pending commitment started an epoch at %d", h)
	}
	if !f.bindAt(t, f.secret, f.newKey.addr, m) {
		t.Fatal("the copy at m, with C in force, was not stored")
	}
	if ec, h := epochOf(f.owner.addr); ec != c.ByteValue || h != m {
		t.Fatalf("the copy at m started no epoch of C: (%x, %d)", ec, h)
	}
	atTip(t, m-1+epochD)
	if err := revealVerdict(t, f.reveal(t, f.secret, f.newKey, f.newKey)); err != nil {
		t.Fatalf("the reveal of the bind made at m: %v", err)
	}
}

// The tag of a bind made while its commitment was pending is public once
// the bind was pooled. An outsider who starts the commitment's epoch with a
// junk bind timed to close its window when a stored copy would be pruned
// holds nothing: the pending bind was not stored, so the owner's bind in
// that window is stored and its reveal applies.
func TestPendingBindDoesNotBlockThePayload(t *testing.T) {
	defer account.TakeWriterForTest()()

	f := newRecoveryFixture(t)
	c := commitOf(t, f.secret)
	m := 1000 + common.RecoveryCommitMaturityBlocks
	pendUntil(t, f, c, m)
	tag, _ := common.RecoveryTag(f.secret)
	p := m - 1
	if f.bindAt(t, f.secret, f.newKey.addr, p) {
		t.Fatal("a bind made while its commitment was pending was stored")
	}
	E := p + epochX + 1 - epochW
	if !f.bindPayloadAt(t, tag, [32]byte{0xEE}, E) {
		t.Fatal("the junk bind was not stored")
	}
	if _, h := epochOf(f.owner.addr); h != E {
		t.Fatalf("the junk bind opened no epoch at %d (%d)", E, h)
	}
	owner := E + epochW - 1
	if !f.bindAt(t, f.secret, f.newKey.addr, owner) {
		t.Fatalf("the owner's bind in the window at %d was not stored", owner)
	}
	atTip(t, owner+epochD-1)
	if err := revealVerdict(t, f.reveal(t, f.secret, f.newKey, f.newKey)); err != nil {
		t.Fatalf("the reveal of the owner's bind in the window: %v", err)
	}
}

// Only a bind of the identity's still-pending commitment is left unstored:
// a bind whose tag opens no commitment of the identity, an address reveal's
// bind (an identity with no commitment) and a bind of the commitment in
// force are stored as before while another commitment is pending.
func TestOtherBindsStoredWhileACommitmentIsPending(t *testing.T) {
	defer account.TakeWriterForTest()()

	f := newRecoveryFixture(t)
	s2 := recoverySecret(7)
	h := int64(5000)
	acc := account.GetAccount(f.owner.addr.ByteValue, 0)
	acc.RecoveryPendingCommit, acc.RecoveryPendingHeight = commitOf(t, s2).ByteValue, h-10
	account.SetAccountForTest(acc)
	if a := account.GetAccount(f.owner.addr.ByteValue, 0); a.EffectiveRecoveryCommit(h) != commitOf(t, f.secret).ByteValue {
		t.Fatal("setup: the old commitment is not in force")
	}
	if !f.bindPayloadAt(t, [32]byte{0x51}, [32]byte{1}, h) {
		t.Fatal("a bind whose tag opens nothing was not stored")
	}
	var bare common.Address
	bare.ByteValue[0] = 0xAB
	if ok, err := account.ApplyRecoveryBind(bare, [32]byte{0x52}, [32]byte{2}, h); err != nil || !ok {
		t.Fatalf("an address reveal's bind: stored %v, err %v", ok, err)
	}
	if !f.bindAt(t, f.secret, f.newKey.addr, h) {
		t.Fatal("a bind of the commitment in force was not stored")
	}
	if ec, eh := epochOf(f.owner.addr); ec != commitOf(t, f.secret).ByteValue || eh != h {
		t.Fatalf("the bind of the commitment in force started no epoch: (%x, %d)", ec, eh)
	}
	if f.bindAt(t, s2, f.newKey.addr, h) {
		t.Fatal("a bind of the pending commitment was stored")
	}
}
