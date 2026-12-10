package blocks

// Delta review M1 and its re-check R1 (keys12-dev): an identity with
// commitments stores only a bind whose tag opens its effective commitment.
// A bind of any other commitment - still pending, a change still held in
// escrow or multisig, a next commitment a fork has not installed - could
// never be revealed (it lies outside every window of that commitment once in
// force), and a stored copy would turn every later bind of the payload into a
// repeat, holding the owner's recovery for one to two expiry periods. The
// block takes the bind and its fee; it starts nothing. An identity with no
// commitments (the address reveal's case) stores its binds as before.

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsPool"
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

// While another commitment is pending, the bind of the commitment in force
// is stored and starts its epoch; a bind of the pending one and a bind whose
// tag opens nothing of the identity are not stored (R1), and an address
// reveal's bind (an identity with no commitments) is stored as before.
func TestWhichBindsAreStoredWhileACommitmentIsPending(t *testing.T) {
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
	if f.bindPayloadAt(t, [32]byte{0x51}, [32]byte{1}, h) {
		t.Fatal("a bind whose tag opens nothing of an identity with commitments was stored")
	}
	var bare common.Address
	bare.ByteValue[0] = 0xAB
	if ok, err := account.ApplyRecoveryBind(bare, [32]byte{0x52}, [32]byte{2}, h); err != nil || !ok {
		t.Fatalf("an address reveal's bind: stored %v, err %v", ok, err)
	}
	if f.bindAt(t, s2, f.newKey.addr, h) {
		t.Fatal("a bind of the pending commitment was stored")
	}
	if _, eh := epochOf(f.owner.addr); eh != 0 {
		t.Fatalf("an unstored bind started an epoch at %d", eh)
	}
	if !f.bindAt(t, f.secret, f.newKey.addr, h) {
		t.Fatal("a bind of the commitment in force was not stored")
	}
	if ec, eh := epochOf(f.owner.addr); ec != commitOf(t, f.secret).ByteValue || eh != h {
		t.Fatalf("the bind of the commitment in force started no epoch: (%x, %d)", ec, eh)
	}
}

// R1: a bind whose tag opens a commitment neither in force nor pending at its
// block - the next one the owner means to set - is not stored and starts
// nothing. Once that commitment is in force the owner's bind of the same
// payload is stored, starts its epoch and its reveal applies.
func TestBindOfANotYetPendingCommitmentNotStored(t *testing.T) {
	defer account.TakeWriterForTest()()

	f := newRecoveryFixture(t) // C1 = C(secret(1)) in force
	s2 := recoverySecret(7)
	c2 := commitOf(t, s2)
	p := int64(5000)
	if f.bindAt(t, s2, f.newKey.addr, p) {
		t.Fatal("a bind of a commitment neither in force nor pending was stored")
	}
	if _, h := epochOf(f.owner.addr); h != 0 {
		t.Fatalf("it started an epoch at %d", h)
	}
	m := p + 10 + common.RecoveryCommitMaturityBlocks
	pendUntil(t, f, c2, m)
	if !f.bindAt(t, s2, f.newKey.addr, m) {
		t.Fatal("the owner's bind once C2 is in force was not stored")
	}
	if ec, h := epochOf(f.owner.addr); ec != c2.ByteValue || h != m {
		t.Fatalf("the owner's bind started no epoch of C2: (%x, %d)", ec, h)
	}
	atTip(t, m-1+epochD)
	if err := revealVerdict(t, f.reveal(t, s2, f.newKey, f.newKey)); err != nil {
		t.Fatalf("the reveal of the owner's bind: %v", err)
	}
}

// R1 on the block path: a commitment change held in escrow is neither in
// force nor pending. A bind of it in a block while it is held is kept by the
// check and the producer and pays its fee at application; nothing is stored
// and no epoch starts. Once the change has settled and matured, the owner's
// bind of the same payload is stored, starts its epoch, and the reveal D
// blocks later applies.
func TestBindOfAHeldCommitmentChangeOnBlockPath(t *testing.T) {
	defer account.TakeWriterForTest()()
	t.Cleanup(account.SnapshotStateForTest())

	f := newRecoveryFixture(t)
	payer := fundedPayer(t)
	freshPolicyPools(t)
	withAccountPolicy(t, f.owner.addr, epochD)
	c := newKeys12Chain(t)
	s3 := recoverySecret(5)
	c3 := commitOf(t, s3)

	a := common.GetHeight() + 1
	c.at(t, a)
	change := heldCommitmentChange(t, f.owner, c3, 21)
	c.apply(t, a, change)
	if !transactionsPool.PoolTxEscrow.HasTransaction(change.Hash.GetBytes()) {
		t.Fatal("setup: the commitment change is not held in escrow")
	}

	c.at(t, a+1)
	before := account.GetAccount(payer.addr.ByteValue, 0).Balance
	c.apply(t, a+1, f.fixtureBindTx(t, payer, s3, f.newKey.addr, 1))
	if after := account.GetAccount(payer.addr.ByteValue, 0).Balance; after >= before {
		t.Fatalf("the bind paid no fee: balance %d -> %d", before, after)
	}
	if keys12BindStored(f, s3, f.newKey.addr) {
		t.Fatal("a bind of a commitment change held in escrow was stored")
	}
	if _, h := epochOf(f.owner.addr); h != 0 {
		t.Fatalf("it started an epoch at %d", h)
	}

	s := a + epochD
	c.at(t, s)
	c.apply(t, s)
	if acc := account.GetAccount(f.owner.addr.ByteValue, s); acc.RecoveryPendingCommit != c3.ByteValue || acc.RecoveryPendingHeight != s {
		t.Fatalf("setup: the escrow did not settle at %d", s)
	}
	m := s + common.RecoveryCommitMaturityBlocks
	c.at(t, m)
	c.apply(t, m, f.fixtureBindTx(t, payer, s3, f.newKey.addr, 2))
	if !keys12BindStored(f, s3, f.newKey.addr) {
		t.Fatal("the owner's bind once the change is in force was not stored")
	}
	if ec, h := epochOf(f.owner.addr); ec != c3.ByteValue || h != m {
		t.Fatalf("the owner's bind started no epoch of the change: (%x, %d)", ec, h)
	}
	c.at(t, m+epochD)
	c.apply(t, m+epochD, f.reveal(t, s3, f.newKey, f.newKey))
	if acc := account.GetAccount(f.owner.addr.ByteValue, 0); acc.RecoveryCommit != f.next.ByteValue {
		t.Fatal("the reveal did not apply")
	}
}

// R1 leaves the address reveal as it was: the bind of an unopened identity
// (no commitments) is stored on the block path, and the reveal D blocks later
// opens the account.
func TestAddressRevealBindStoredOnBlockPath(t *testing.T) {
	defer account.TakeWriterForTest()()

	o := newAddressOpening(t)
	payer := fundedPayer(t)
	h := common.GetHeight() + 1
	atTip(t, h-1)
	tag, _ := common.RecoveryTag(o.old.pub)
	payload, _ := common.AddressOpenPayload(o.id, o.newKey.addr, o.next, o.spare, o.old.pub)
	if kept, err := judgeBlock(t, h, bindTx(t, payer, o.id, tag, payload, 1)); err != nil || len(kept) != 1 {
		t.Fatalf("the bind's block: check %v, kept %d", err, len(kept))
	}
	if b, ok := account.GetRecoveryBind(common.RecoveryBindKey(o.id, tag, payload)); !ok || b.Height != h {
		t.Fatalf("the address reveal's bind was not stored at %d (%v, %d)", h, ok, b.Height)
	}
	r := h + common.RecoveryBindDelayBlocks
	atTip(t, r-1)
	if kept, err := judgeBlock(t, r, o.reveal(t, o.old, o.oldSignature(t, o.old), o.newKey)); err != nil || len(kept) != 1 {
		t.Fatalf("the reveal's block: check %v, kept %d", err, len(kept))
	}
	if acc := account.GetAccount(o.id.ByteValue, 0); acc.RecoveryCommit != o.next.ByteValue || acc.SpareCommit != o.spare.ByteValue {
		t.Fatal("the address reveal did not open the account")
	}
}
