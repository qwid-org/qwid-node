package blocks

// KEYS-12 (fix plan 02, review F7): the bind epoch. A commitment reveal counts
// only with a bind made in the first common.RecoveryBindWindowBlocks blocks of
// its commitment's epoch, which the first bind for the effective commitment
// starts. A copier learns S from the owner's reveal, at least
// RecoveryBindDelayBlocks after the owner's bind, so its bind lands past the
// window on every branch a node adopts.

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

const (
	epochD = common.RecoveryBindDelayBlocks
	epochW = common.RecoveryBindWindowBlocks
	epochX = common.RecoveryBindExpiryBlocks
)

// atTip makes h the tip: transactions are judged for block h+1.
func atTip(t *testing.T, h int64) {
	t.Helper()
	prev := common.GetHeight()
	common.SetHeight(h)
	t.Cleanup(func() { common.SetHeight(prev) })
}

// revealVerdict is what Verify and RevealBindHeight say of tx at the tip;
// they must agree.
func revealVerdict(t *testing.T, tx transactionsDefinition.Transaction) error {
	t.Helper()
	_, err := transactionsDefinition.RevealBindHeight(tx, common.GetHeight())
	if ok := verifyNow(tx); ok != (err == nil) {
		t.Fatalf("Verify says %v, RevealBindHeight %v", ok, err)
	}
	return err
}

func mustOutsideEpoch(t *testing.T, err error, what string) {
	t.Helper()
	if !errors.Is(err, transactionsDefinition.ErrRevealBindOutsideEpoch) || !transactionsDefinition.RevealCanNeverApply(err) {
		t.Fatalf("%s: %v, want a never-apply ErrRevealBindOutsideEpoch", what, err)
	}
}

// mustFindNoBind: a bind of the effective commitment in its epoch's tail is
// not stored (review F1), so a reveal of its payload finds no bind.
func mustFindNoBind(t *testing.T, err error, what string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "no recovery bind") || !transactionsDefinition.RevealCanNeverApply(err) {
		t.Fatalf("%s: %v, want a never-apply no recovery bind", what, err)
	}
}

func epochOf(id common.Address) ([common.AddressLength]byte, int64) {
	a := account.GetAccount(id.ByteValue, 0)
	return a.RecoveryEpochCommit, a.RecoveryEpochHeight
}

func commitOf(t *testing.T, secret []byte) common.Address {
	t.Helper()
	c, err := common.RecoveryCommitment(secret)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// bindAt records a bind of secret for newKey made at height h, with its
// effect on the identity's bind epoch, as bind apply records both.
func (f recoveryFixture) bindAt(t *testing.T, secret []byte, newKey common.Address, h int64) bool {
	t.Helper()
	tag, _ := common.RecoveryTag(secret)
	payload, _ := common.RecoveryPayload(f.owner.addr, newKey, f.next, secret)
	return f.bindPayloadAt(t, tag, payload, h)
}

// bindPayloadAt is bindAt for any payload under tag - a junk bind of a
// copied tag, say. It reports whether the bind was stored.
func (f recoveryFixture) bindPayloadAt(t *testing.T, tag, payload [32]byte, h int64) bool {
	defer account.TakeWriterForTest()()

	t.Helper()
	ok, err := account.ApplyRecoveryBind(f.owner.addr, tag, payload, h)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

// fundedPayer is a funded identity holding both keys, registered in the
// test's registry as it stands (registeredStageBKey would start a fresh
// database), that sends binds for others.
func fundedPayer(t *testing.T) stageBKey {
	t.Helper()
	p := freshPrimaryKey(t)
	var pk common.PubKey
	if err := pk.Init(p.pub, p.addr); err != nil {
		t.Fatal(err)
	}
	pk.MainAddress = p.addr
	if err := StorePubKey(pk); err != nil {
		t.Fatal(err)
	}
	if err := StorePubKeyInPatriciaTrie(pk, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	spare := secondaryKey(t)
	registerKey(t, enclosed(t, spare, p.addr, false))
	p.spare = &spare
	account.SetAccountForTest(account.Account{Address: p.addr.ByteValue, Balance: 1_000_000_000})
	return p
}

// fixtureBindTx is payer's bind for f's identity: secret's tag, newKey's payload.
func (f recoveryFixture) fixtureBindTx(t *testing.T, payer stageBKey, secret []byte, newKey common.Address, nonce int64) transactionsDefinition.Transaction {
	t.Helper()
	tag, _ := common.RecoveryTag(secret)
	payload, _ := common.RecoveryPayload(f.owner.addr, newKey, f.next, secret)
	return bindTx(t, payer, f.owner.addr, tag, payload, nonce)
}

// The copier binds with S read from the owner's reveal: its bind is D blocks
// after the owner's, in the epoch's tail, and is not stored. Its reveal finds
// no bind and the block check refuses it; the owner's is not refused.
func TestCopierBindOutsideEpochRefused(t *testing.T) {
	common.SetConsensusRulesForTest(t, common.ConsensusRulesV2) // KEYS-12 is a v2 rule
	defer account.TakeWriterForTest()()

	f := newRecoveryFixture(t)
	tip := common.GetHeight()
	o := tip + 1 - 2*epochD
	f.bindAt(t, f.secret, f.newKey.addr, o)
	copier := freshPrimaryKey(t)
	if f.bindAt(t, f.secret, copier.addr, o+epochD) {
		t.Fatal("the copier's bind in the epoch's tail was stored")
	}

	theft := f.reveal(t, f.secret, copier, copier)
	mustFindNoBind(t, revealVerdict(t, theft), "the copier's reveal")
	freshMainPool(t)
	last := parentAt(t, tip)
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, theft)...), last, nil, true, NoAttestationSettlement(last)); err == nil {
		t.Fatal("the block check accepted the copier's reveal")
	}
	if err := revealVerdict(t, f.reveal(t, f.secret, f.newKey, f.newKey)); err != nil {
		t.Fatalf("the owner's reveal was refused: %v", err)
	}
}

// The window is [e, e+W): a bind at e+W-1 counts; one at e+W lies in the
// epoch's tail and is not stored.
func TestWindowBoundary(t *testing.T) {
	common.SetConsensusRulesForTest(t, common.ConsensusRulesV2) // KEYS-12 is a v2 rule
	defer account.TakeWriterForTest()()

	f := newRecoveryFixture(t)
	e := common.GetHeight() + 1 - 2*epochD
	f.bindAt(t, f.secret, f.newKey.addr, e)
	last, past := freshPrimaryKey(t), freshPrimaryKey(t)
	f.bindAt(t, f.secret, last.addr, e+epochW-1)
	if f.bindAt(t, f.secret, past.addr, e+epochW) {
		t.Fatal("a bind at e+W was stored")
	}
	if c, h := epochOf(f.owner.addr); c != commitOf(t, f.secret).ByteValue || h != e {
		t.Fatalf("epoch (%x, %d), want the first bind's height %d", c, h, e)
	}
	if err := revealVerdict(t, f.reveal(t, f.secret, last, last)); err != nil {
		t.Fatalf("a bind at e+W-1 = e+%d was refused: %v", epochW-1, err)
	}
	mustFindNoBind(t, revealVerdict(t, f.reveal(t, f.secret, past, past)), "a bind at e+W")
}

// Review F7 (b), the exact boundary. The owner's reveal is public from the
// first tip it verifies at, o+D-1. The deepest branch a node adopts from that
// tip keeps our blocks up to tip-MaxForkRewindDepth
// (syncService.forkTooDeep, pinned by
// TestForkDepthBoundaryKeepsCopierOutsideRecoveryWindow), so the copier's
// earliest bind is at the next height - one block past the window. With W = D
// it would count.
func TestCopierBindOnForkOutsideWindow(t *testing.T) {
	common.SetConsensusRulesForTest(t, common.ConsensusRulesV2) // KEYS-12 is a v2 rule
	defer account.TakeWriterForTest()()

	f := newRecoveryFixture(t)
	o := common.GetHeight() - 1000
	f.bindAt(t, f.secret, f.newKey.addr, o) // o = e
	owner := f.reveal(t, f.secret, f.newKey, f.newKey)
	public := o + epochD - 1
	atTip(t, public-1)
	if err := revealVerdict(t, owner); !errors.Is(err, transactionsDefinition.ErrRevealBindImmature) {
		t.Fatalf("one tip before %d the owner's reveal: %v, want immature", public, err)
	}
	atTip(t, public)
	if err := revealVerdict(t, owner); err != nil {
		t.Fatalf("the owner's reveal at tip %d: %v", public, err)
	}
	first := public - common.MaxForkRewindDepth + 1 // the fork's first block
	copier := freshPrimaryKey(t)
	if f.bindAt(t, f.secret, copier.addr, first) {
		t.Fatal("the copier's bind on the fork, past the window, was stored")
	}
	atTip(t, first+epochD-1)
	mustFindNoBind(t, revealVerdict(t, f.reveal(t, f.secret, copier, copier)), "the copier's reveal on the fork")
	if first != o+epochW+1 {
		t.Fatalf("first height on the fork %d = e+%d, want e+W+1 (one block of margin)", first, first-o)
	}
}

// A front-runner copies the tag from the owner's pooled bind and lands first:
// its bind starts the epoch, and every bind of the window counts - the owner's
// included, even at the window's last block.
func TestFrontRunBindKeepsOwnerInWindow(t *testing.T) {
	common.SetConsensusRulesForTest(t, common.ConsensusRulesV2) // KEYS-12 is a v2 rule
	defer account.TakeWriterForTest()()

	f := newRecoveryFixture(t)
	payer := fundedPayer(t)
	e := common.GetHeight() - 1000
	tag, _ := common.RecoveryTag(f.secret)
	if err := ProcessTransaction(bindTx(t, payer, f.owner.addr, tag, [32]byte{0xEE}, 1), e, 0); err != nil {
		t.Fatal(err)
	}
	if c, h := epochOf(f.owner.addr); c != commitOf(t, f.secret).ByteValue || h != e {
		t.Fatalf("the front-run bind did not start the epoch: (%x, %d)", c, h)
	}
	if err := ProcessTransaction(f.fixtureBindTx(t, payer, f.secret, f.newKey.addr, 2), e+epochW-1, 0); err != nil {
		t.Fatal(err)
	}
	if _, h := epochOf(f.owner.addr); h != e {
		t.Fatalf("the owner's bind restarted the running epoch at %d", h)
	}
	atTip(t, e+epochW-1+epochD-1)
	if err := revealVerdict(t, f.reveal(t, f.secret, f.newKey, f.newKey)); err != nil {
		t.Fatalf("the owner's reveal after a front-run bind: %v", err)
	}
}

// The epoch outlives every bind of its window: a bind at e+W-1 is usable up
// to e+W-1+X, a bind in the tail before e+W+X is not stored, and only a bind
// at e+W+X or later starts the next epoch.
func TestEpochEndsAfterBindExpiry(t *testing.T) {
	common.SetConsensusRulesForTest(t, common.ConsensusRulesV2) // KEYS-12 is a v2 rule
	defer account.TakeWriterForTest()()

	f := newRecoveryFixture(t)
	e := int64(1000)
	f.bindAt(t, f.secret, f.newKey.addr, e)
	late := freshPrimaryKey(t)
	f.bindAt(t, f.secret, late.addr, e+epochW-1)
	atTip(t, e+epochW-1+epochX-1)
	if err := revealVerdict(t, f.reveal(t, f.secret, late, late)); err != nil {
		t.Fatalf("the window's last bind at its expiry: %v", err)
	}
	again := freshPrimaryKey(t)
	if f.bindAt(t, f.secret, again.addr, e+epochW+epochX-1) {
		t.Fatal("a bind in the epoch's tail was stored")
	}
	if _, h := epochOf(f.owner.addr); h != e {
		t.Fatalf("a bind before the epoch's end restarted it at %d", h)
	}
	next := freshPrimaryKey(t)
	f.bindAt(t, f.secret, next.addr, e+epochW+epochX)
	if _, h := epochOf(f.owner.addr); h != e+epochW+epochX {
		t.Fatalf("no new epoch at e+W+X: %d", h)
	}
	atTip(t, e+epochW+epochX+epochD-1)
	if err := revealVerdict(t, f.reveal(t, f.secret, next, next)); err != nil {
		t.Fatalf("a bind of the new epoch: %v", err)
	}
	mustFindNoBind(t, revealVerdict(t, f.reveal(t, f.secret, again, again)), "a bind made in the old epoch past its window")
}

// A bind whose tag opens nothing of the identity - not the effective
// commitment - starts no epoch and writes nothing to the identity's record.
func TestMismatchedTagStartsNoEpoch(t *testing.T) {
	common.SetConsensusRulesForTest(t, common.ConsensusRulesV2) // KEYS-12 is a v2 rule
	defer account.TakeWriterForTest()()

	f := newRecoveryFixture(t)
	payer := fundedPayer(t)
	before := account.EncodeAccount(account.GetAccount(f.owner.addr.ByteValue, 0))
	h := common.GetHeight() - 1000
	if err := ProcessTransaction(f.fixtureBindTx(t, payer, recoverySecret(9), f.newKey.addr, 1), h, 0); err != nil {
		t.Fatal(err)
	}
	if after := account.EncodeAccount(account.GetAccount(f.owner.addr.ByteValue, 0)); !bytes.Equal(after, before) {
		t.Fatalf("a bind of another tag changed the identity's record: %x -> %x", before, after)
	}
	if err := ProcessTransaction(f.fixtureBindTx(t, payer, f.secret, f.newKey.addr, 2), h+epochW, 0); err != nil {
		t.Fatal(err)
	}
	if c, eh := epochOf(f.owner.addr); c != commitOf(t, f.secret).ByteValue || eh != h+epochW {
		t.Fatalf("the owner's bind did not start the epoch: (%x, %d)", c, eh)
	}
}

// Address reveals keep the old rule: their tag is a public key's hash, their
// bind starts no epoch (the account holds no commitment), and any matured,
// unexpired bind with the reveal's payload counts, however late.
func TestAddressRevealBindsUnchanged(t *testing.T) {
	common.SetConsensusRulesForTest(t, common.ConsensusRulesV2) // KEYS-12 is a v2 rule
	defer account.TakeWriterForTest()()

	o := newAddressOpening(t)
	other := secondaryKey(t)
	if !o.bind(t, o.old.pub, other.addr, epochD+epochW+500) || !o.bind(t, o.old.pub, o.newKey.addr, epochD) {
		t.Fatal("an address reveal's bind was not stored")
	}
	if c, h := epochOf(o.id); c != ([common.AddressLength]byte{}) || h != 0 {
		t.Fatalf("an address reveal's bind started an epoch (%x, %d)", c, h)
	}
	if err := revealVerdict(t, o.reveal(t, o.old, o.oldSignature(t, o.old), o.newKey)); err != nil {
		t.Fatalf("an address reveal with a late bind was refused: %v", err)
	}
}

// Verify and RevealBindHeight draw the window at the same heights, before
// and inside the epoch, for a bind made before the epoch's start too (one the
// commitment was pending at, say).
func TestRevealWindowSameInVerifyAndBindHeight(t *testing.T) {
	common.SetConsensusRulesForTest(t, common.ConsensusRulesV2) // KEYS-12 is a v2 rule
	defer account.TakeWriterForTest()()

	f := newRecoveryFixture(t)
	e := common.GetHeight() + 1 - epochD - epochW - 10
	tag, _ := common.RecoveryTag(f.secret)
	var atStart stageBKey
	for _, b := range []int64{e - 1, e, e + epochW - 1, e + epochW} {
		key := freshPrimaryKey(t)
		if b == e {
			atStart = key
		}
		payload, _ := common.RecoveryPayload(f.owner.addr, key.addr, f.next, f.secret)
		account.AddRecoveryBind(common.RecoveryBindKey(f.owner.addr, tag, payload), account.RecoveryBind{Identity: f.owner.addr.ByteValue, Payload: payload, Height: b})
		acc := account.GetAccount(f.owner.addr.ByteValue, 0)
		acc.RecoveryEpochCommit, acc.RecoveryEpochHeight = commitOf(t, f.secret).ByteValue, e
		account.SetAccountForTest(acc)
		err := revealVerdict(t, f.reveal(t, f.secret, key, key))
		if in := b >= e && b < e+epochW; in != (err == nil) {
			t.Fatalf("bind at e%+d: %v", b-e, err)
		} else if !in {
			mustOutsideEpoch(t, err, "a bind outside the window")
		}
	}
	// No epoch of this commitment: every bind is outside.
	acc := account.GetAccount(f.owner.addr.ByteValue, 0)
	acc.RecoveryEpochCommit = commitOf(t, recoverySecret(9)).ByteValue
	account.SetAccountForTest(acc)
	mustOutsideEpoch(t, revealVerdict(t, f.reveal(t, f.secret, atStart, atStart)), "an epoch of another commitment")
}

// judgeBlock is block h on the parent at h-1 as a validator and the producer
// see it: the block check of txs, the producer's filter of txs, and the block
// check of what the filter keeps, which must pass. It then applies the kept
// transactions as block application does (in block order, each on the state
// the earlier ones built) and returns them with the first check's verdict.
func judgeBlock(t *testing.T, h int64, txs ...transactionsDefinition.Transaction) ([]transactionsDefinition.Transaction, error) {
	t.Helper()
	atTip(t, h-1)
	freshMainPool(t)
	last := parentAt(t, h-1)
	_, _, checkErr := CheckBlockTransfers(childOf(last, pooled(t, txs...)...), last, nil, true, NoAttestationSettlement(last))
	freshMainPool(t, txs...)
	kept := FilterUnbuildableTransactions(txs, h)
	if (checkErr == nil) != (len(kept) == len(txs)) {
		t.Fatalf("block %d: the check says %v, the producer keeps %d of %d", h, checkErr, len(kept), len(txs))
	}
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, kept...)...), last, nil, true, NoAttestationSettlement(last)); err != nil {
		t.Fatalf("block %d: the block the producer builds is refused: %v", h, err)
	}
	for _, tx := range kept {
		if err := ProcessTransaction(tx, h, 0); err != nil {
			t.Fatalf("block %d: the accepted block fails at application: %v", h, err)
		}
	}
	return kept, checkErr
}

// Check 2 of the reset brief: check and application agree where the
// effective commitment changes at the block's own height. A reveal is judged
// on the parent's epoch; a bind of the block changes the epoch only where the
// parent had none running, so the reveal already failed there.
func TestEpochOnApplyMatchesCheck(t *testing.T) {
	common.SetConsensusRulesForTest(t, common.ConsensusRulesV2) // KEYS-12 is a v2 rule
	t.Run("commitment maturing at the block", func(t *testing.T) {
		defer account.TakeWriterForTest()()
		f := newRecoveryFixture(t)
		payer := fundedPayer(t)
		h := common.GetHeight() + 1
		s2 := recoverySecret(6)
		if err := account.SetAccountCommitments(f.owner.addr.ByteValue, [common.AddressLength]byte{}, commitOf(t, s2).ByteValue, h-common.RecoveryCommitMaturityBlocks, false); err != nil {
			t.Fatal(err)
		}
		acc := account.GetAccount(f.owner.addr.ByteValue, 0)
		if acc.EffectiveRecoveryCommit(h-1) != commitOf(t, f.secret).ByteValue || acc.EffectiveRecoveryCommit(h) != commitOf(t, s2).ByteValue {
			t.Fatal("setup: the new commitment does not mature at the block")
		}
		f.bindAt(t, s2, f.newKey.addr, h-epochD) // made while pending: no epoch
		reveal := f.reveal(t, s2, f.newKey, f.newKey)
		bind := f.fixtureBindTx(t, payer, s2, freshPrimaryKey(t).addr, 1)
		kept, checkErr := judgeBlock(t, h, bind, reveal)
		if checkErr == nil || len(kept) != 1 || kept[0].Hash != bind.Hash {
			t.Fatalf("a reveal whose bind predates the epoch was accepted: %v, kept %d", checkErr, len(kept))
		}
		if c, eh := epochOf(f.owner.addr); c != commitOf(t, s2).ByteValue || eh != h {
			t.Fatalf("the bind at maturity started no epoch: (%x, %d)", c, eh)
		}
	})
	t.Run("commitment settled from escrow", func(t *testing.T) {
		defer account.TakeWriterForTest()()
		f := newRecoveryFixture(t)
		payer := fundedPayer(t)
		freshPolicyPools(t)
		withAccountPolicy(t, f.owner.addr, 10)
		h := common.GetHeight() + 1
		c3 := commitOf(t, recoverySecret(5))
		reg := commitmentRegistration(t, f.owner, f.owner.spare.addr, &c3, 21)
		if err := ProcessTransaction(reg, h-10, 0); err != nil {
			t.Fatal(err)
		}
		if !transactionsPool.PoolTxEscrow.HasTransaction(reg.Hash.GetBytes()) {
			t.Fatal("setup: the commitment change is not held")
		}
		if _, checkErr := judgeBlock(t, h, f.fixtureBindTx(t, payer, f.secret, f.newKey.addr, 1)); checkErr != nil {
			t.Fatal(checkErr)
		}
		if err := ProcessTransactionsEscrow(h, nil); err != nil {
			t.Fatal(err)
		}
		acc := account.GetAccount(f.owner.addr.ByteValue, 0)
		if acc.RecoveryPendingCommit != c3.ByteValue || acc.EffectiveRecoveryCommit(h) != commitOf(t, f.secret).ByteValue {
			t.Fatal("setup: the held change did not settle as pending")
		}
		if c, eh := epochOf(f.owner.addr); c != commitOf(t, f.secret).ByteValue || eh != h {
			t.Fatalf("epoch (%x, %d) after the settlement, want the bind's", c, eh)
		}
		atTip(t, h+epochD-1)
		if err := revealVerdict(t, f.reveal(t, f.secret, f.newKey, f.newKey)); err != nil {
			t.Fatalf("the reveal of the commitment in force: %v", err)
		}
	})
	// A multisig account's commitment change settles inside the transaction
	// loop (settleCommitment, as the escrow settlement does after it): it
	// first puts a pending commitment that matures at h in force
	// (promoteMatured), so the effective commitment at h - and an epoch a
	// bind earlier in the block started for it - stands.
	t.Run("commitment settled inside the block over one maturing at it", func(t *testing.T) {
		defer account.TakeWriterForTest()()
		f := newRecoveryFixture(t)
		payer := fundedPayer(t)
		h := common.GetHeight() + 1
		s2 := recoverySecret(6)
		if err := account.SetAccountCommitments(f.owner.addr.ByteValue, [common.AddressLength]byte{}, commitOf(t, s2).ByteValue, h-common.RecoveryCommitMaturityBlocks, false); err != nil {
			t.Fatal(err)
		}
		if _, checkErr := judgeBlock(t, h, f.fixtureBindTx(t, payer, s2, f.newKey.addr, 1)); checkErr != nil {
			t.Fatal(checkErr)
		}
		c3 := commitOf(t, recoverySecret(5))
		if err := settleCommitment(commitmentRegistration(t, f.owner, f.owner.spare.addr, &c3, 21), h); err != nil {
			t.Fatal(err)
		}
		acc := account.GetAccount(f.owner.addr.ByteValue, 0)
		if acc.EffectiveRecoveryCommit(h) != commitOf(t, s2).ByteValue || acc.RecoveryPendingCommit != c3.ByteValue {
			t.Fatal("the settlement changed the commitment in force at its own block")
		}
		if c, eh := epochOf(f.owner.addr); c != commitOf(t, s2).ByteValue || eh != h {
			t.Fatalf("epoch (%x, %d) after the settlement, want the bind's", c, eh)
		}
		atTip(t, h+epochD-1)
		if err := revealVerdict(t, f.reveal(t, s2, f.newKey, f.newKey)); err != nil {
			t.Fatalf("the reveal of the commitment in force: %v", err)
		}
	})
	// The identity pays for its own bind: the fee and the epoch both land
	// (the bind's two writes to one account, neither over the other).
	t.Run("self-paid bind", func(t *testing.T) {
		defer account.TakeWriterForTest()()
		f := newRecoveryFixture(t)
		h := common.GetHeight() + 1
		before := account.GetAccount(f.owner.addr.ByteValue, 0).Balance
		bind := f.fixtureBindTx(t, f.owner, f.secret, f.newKey.addr, 1)
		if _, checkErr := judgeBlock(t, h, bind); checkErr != nil {
			t.Fatal(checkErr)
		}
		after := account.GetAccount(f.owner.addr.ByteValue, 0)
		if fee, err := bind.CalcFee(); err != nil || fee <= 0 || after.Balance != before-fee {
			t.Fatalf("balance %d -> %d, want the fee %d taken", before, after.Balance, fee)
		}
		if after.RecoveryEpochCommit != commitOf(t, f.secret).ByteValue || after.RecoveryEpochHeight != h {
			t.Fatalf("epoch (%x, %d), want the bind's", after.RecoveryEpochCommit, after.RecoveryEpochHeight)
		}
	})
	t.Run("break block voiding pending commitments", func(t *testing.T) {
		defer account.TakeWriterForTest()()
		f := newRecoveryFixture(t)
		payer := fundedPayer(t)
		h := common.GetHeight() + 1
		s2 := recoverySecret(6)
		pendingAt := h - 5
		if err := account.SetAccountCommitments(f.owner.addr.ByteValue, [common.AddressLength]byte{}, commitOf(t, s2).ByteValue, pendingAt, false); err != nil {
			t.Fatal(err)
		}
		if _, checkErr := judgeBlock(t, h, f.fixtureBindTx(t, payer, f.secret, f.newKey.addr, 1), f.fixtureBindTx(t, payer, s2, f.newKey.addr, 2)); checkErr != nil {
			t.Fatal(checkErr)
		}
		pausePrimaryAt(t, h)
		if c, eh := epochOf(f.owner.addr); c != commitOf(t, f.secret).ByteValue || eh != h {
			t.Fatalf("epoch (%x, %d) after the break, want the commitment in force from %d", c, eh, h)
		}
		matured := pendingAt + common.RecoveryCommitMaturityBlocks
		if got := account.GetAccount(f.owner.addr.ByteValue, matured).EffectiveRecoveryCommit(matured); got != commitOf(t, f.secret).ByteValue {
			t.Fatal("setup: the break did not void the pending commitment")
		}
		if !f.bindAt(t, s2, freshPrimaryKey(t).addr, matured) {
			t.Fatal("setup: a bind of the voided commitment was not stored")
		}
		if c, _ := epochOf(f.owner.addr); c == commitOf(t, s2).ByteValue {
			t.Fatal("a voided commitment started an epoch")
		}
	})
	t.Run("two binds and a reveal, epoch running", func(t *testing.T) {
		defer account.TakeWriterForTest()()
		f := newRecoveryFixture(t)
		payer := fundedPayer(t)
		h := common.GetHeight() + 1
		f.bindAt(t, f.secret, f.newKey.addr, h-epochD)
		reveal := f.reveal(t, f.secret, f.newKey, f.newKey)
		b1 := f.fixtureBindTx(t, payer, f.secret, freshPrimaryKey(t).addr, 1)
		b2 := f.fixtureBindTx(t, payer, f.secret, freshPrimaryKey(t).addr, 2)
		restore := account.SnapshotStateForTest()
		for _, order := range [][]transactionsDefinition.Transaction{{b1, b2, reveal}, {reveal, b1, b2}} {
			restore()
			if _, checkErr := judgeBlock(t, h, order...); checkErr != nil {
				t.Fatalf("a reveal in its window beside two binds: %v", checkErr)
			}
			acc := account.GetAccount(f.owner.addr.ByteValue, h)
			if acc.RecoveryCommit != f.next.ByteValue || acc.RecoveryEpochCommit != ([common.AddressLength]byte{}) || acc.RecoveryEpochHeight != 0 {
				t.Fatalf("after the reveal: commitment %x, epoch (%x, %d)", acc.RecoveryCommit, acc.RecoveryEpochCommit, acc.RecoveryEpochHeight)
			}
		}
	})
	t.Run("two binds and a reveal, no epoch on the parent", func(t *testing.T) {
		defer account.TakeWriterForTest()()
		f := newRecoveryFixture(t)
		payer := fundedPayer(t)
		h := common.GetHeight() + 1
		c := commitOf(t, f.secret)
		// The commitment matured after the owner's bind, which started nothing.
		acc := account.GetAccount(f.owner.addr.ByteValue, 0)
		acc.RecoveryCommit = [common.AddressLength]byte{}
		account.SetAccountForTest(acc)
		if err := account.SetAccountCommitments(f.owner.addr.ByteValue, [common.AddressLength]byte{}, c.ByteValue, h-epochD-common.RecoveryCommitMaturityBlocks+10, false); err != nil {
			t.Fatal(err)
		}
		f.bindAt(t, f.secret, f.newKey.addr, h-epochD)
		if cc, _ := epochOf(f.owner.addr); cc != ([common.AddressLength]byte{}) {
			t.Fatal("setup: a bind for a pending commitment started an epoch")
		}
		reveal := f.reveal(t, f.secret, f.newKey, f.newKey)
		k1 := freshPrimaryKey(t)
		b1 := f.fixtureBindTx(t, payer, f.secret, k1.addr, 1)
		b2 := f.fixtureBindTx(t, payer, f.secret, freshPrimaryKey(t).addr, 2)
		kept, checkErr := judgeBlock(t, h, b1, b2, reveal)
		if checkErr == nil || len(kept) != 2 {
			t.Fatalf("the reveal was judged on the block's own epoch: %v, kept %d", checkErr, len(kept))
		}
		if cc, eh := epochOf(f.owner.addr); cc != c.ByteValue || eh != h {
			t.Fatalf("epoch (%x, %d), want the block's first bind", cc, eh)
		}
		// The owner's old bind stays outside for good; a bind of the new
		// window - not the same payload again, whose first height stands - counts.
		atTip(t, h+epochD-1)
		mustOutsideEpoch(t, revealVerdict(t, reveal), "the bind made before the epoch")
		f.bindAt(t, f.secret, f.newKey.addr, h+1)
		mustOutsideEpoch(t, revealVerdict(t, reveal), "the same payload bound again")
		if err := revealVerdict(t, f.reveal(t, f.secret, k1, k1)); err != nil {
			t.Fatalf("a bind of the block's own epoch: %v", err)
		}
	})
}

// Check 3: a rewind across a consume and across an epoch start restores the
// record exactly (journal, root, the account read back), and applying the
// removed blocks again - what kept-suffix re-application does - gives the
// same roots. Check 4: the rewind of exactly MaxForkRewindDepth from the tip
// the owner's reveal became public at, then the copier's bind at the first
// new height, outside the window.
func TestRewindAcrossRecoveryEpoch(t *testing.T) {
	common.SetConsensusRulesForTest(t, common.ConsensusRulesV2) // KEYS-12 is a v2 rule
	defer account.TakeWriterForTest()()

	f := newRecoveryFixture(t) // a fresh database, its registry and state
	owner := account.GetAccount(f.owner.addr.ByteValue, 0)
	defer account.BindStoreForTest(State.Native())()
	account.SetAccountForTest(owner)
	payer := fundedPayer(t)
	o := common.GetHeight() - 1000
	public := o + epochD - 1
	fork := public - common.MaxForkRewindDepth // the deepest common ancestor
	type point struct {
		root    [32]byte
		records []byte
	}
	points := map[int64]point{}
	persist := func(h int64) {
		t.Helper()
		if err := PersistState(h); err != nil {
			t.Fatal(err)
		}
		root, err := StateRootAt(h)
		if err != nil {
			t.Fatal(err)
		}
		points[h] = point{root, account.NativeRecordsForTest()}
	}
	same := func(h int64) {
		t.Helper()
		root, err := ComputeStateRoot()
		if err != nil {
			t.Fatal(err)
		}
		if root != points[h].root || !bytes.Equal(account.NativeRecordsForTest(), points[h].records) {
			t.Fatalf("state differs from the persist point at %d", h)
		}
	}
	ownerBind := f.fixtureBindTx(t, payer, f.secret, f.newKey.addr, 1)
	ownerReveal := f.reveal(t, f.secret, f.newKey, f.newKey)
	persist(o - 1)
	if err := ProcessTransaction(ownerBind, o, 0); err != nil {
		t.Fatal(err)
	}
	persist(o)
	persist(fork)
	persist(public)
	if err := ProcessTransaction(ownerReveal, public+1, 0); err != nil {
		t.Fatal(err)
	}
	if c, h := epochOf(f.owner.addr); c != ([common.AddressLength]byte{}) || h != 0 {
		t.Fatal("setup: the reveal did not end the epoch")
	}
	persist(public + 1)

	// Across the consume.
	if err := RewindState(public); err != nil {
		t.Fatal(err)
	}
	same(public)
	if c, h := epochOf(f.owner.addr); c != commitOf(t, f.secret).ByteValue || h != o {
		t.Fatalf("the rewind did not restore the epoch: (%x, %d)", c, h)
	}
	// The fork: exactly MaxForkRewindDepth blocks back, the copier's bind at
	// the first new height.
	if err := RewindState(fork); err != nil {
		t.Fatal(err)
	}
	same(fork)
	copier := freshPrimaryKey(t)
	if err := ProcessTransaction(f.fixtureBindTx(t, payer, f.secret, copier.addr, 2), fork+1, 0); err != nil {
		t.Fatal(err)
	}
	if _, h := epochOf(f.owner.addr); h != o {
		t.Fatalf("the copier's bind moved the epoch to %d", h)
	}
	atTip(t, fork+epochD)
	mustFindNoBind(t, revealVerdict(t, f.reveal(t, f.secret, copier, copier)), "the copier's reveal on the adopted branch")

	// Across the epoch's start, then the removed blocks applied again.
	if err := RewindState(o - 1); err != nil {
		t.Fatal(err)
	}
	same(o - 1)
	if c, h := epochOf(f.owner.addr); c != ([common.AddressLength]byte{}) || h != 0 {
		t.Fatalf("the rewind below the epoch's start kept it: (%x, %d)", c, h)
	}
	if err := ProcessTransaction(ownerBind, o, 0); err != nil {
		t.Fatal(err)
	}
	if root, err := ComputeStateRoot(); err != nil || root != points[o].root {
		t.Fatalf("re-applying the bind gives root %x, the first time %x (%v)", root, points[o].root, err)
	}
	if err := ProcessTransaction(ownerReveal, public+1, 0); err != nil {
		t.Fatal(err)
	}
	if root, err := ComputeStateRoot(); err != nil || root != points[public+1].root {
		t.Fatalf("re-applying the reveal gives root %x, the first time %x (%v)", root, points[public+1].root, err)
	}
}

// Check 5: a pooled reveal whose bind lies outside its commitment's window -
// here after the state moved the epoch start back, as adopting a branch with
// an earlier owner bind does - leaves the pool at the next prune, is not
// protected when pooled again, and never reaches the reveal lane.
func TestRevealOutsideWindowLeavesPoolAndLane(t *testing.T) {
	common.SetConsensusRulesForTest(t, common.ConsensusRulesV2) // KEYS-12 is a v2 rule
	defer account.TakeWriterForTest()()

	f := newRecoveryFixture(t)
	tip := common.GetHeight()
	copier := freshPrimaryKey(t)
	b := tip + 1 - epochD
	f.bindAt(t, f.secret, copier.addr, b)
	theft := f.revealVariant(t, copier, true, common.RecoveryRevealGasPrice, tip)
	freshMainPool(t, theft)
	if len(transactionsPool.PoolsTx.ProtectedReveals()) != 1 {
		t.Fatal("setup: the reveal in its window is not protected")
	}
	acc := account.GetAccount(f.owner.addr.ByteValue, 0)
	acc.RecoveryEpochHeight = b - epochW
	account.SetAccountForTest(acc)
	mustOutsideEpoch(t, revealVerdict(t, theft), "the reveal")

	if n := transactionsPool.PoolsTx.PruneDeadReveals(tip, common.MaxProtectedReveals); n != 1 || transactionsPool.PoolsTx.TransactionExists(theft.Hash.GetBytes()) {
		t.Fatalf("the prune dropped %d; the reveal outside its window stays pooled", n)
	}
	p := transactionsPool.NewTransactionPool(100, 0)
	p.AddTransaction(theft, theft.Hash)
	if len(p.ProtectedReveals()) != 0 || len(p.PeekRecoveryReveals()) != 0 {
		t.Fatal("a reveal outside its window is protected or offered to the lane")
	}
	freshMainPool(t, theft)
	if chosen := chooseReveals([]transactionsDefinition.Transaction{theft}, tip+1); len(chosen) != 0 {
		t.Fatal("the reveal lane chose a reveal outside its window")
	}
	if transactionsPool.PoolsTx.TransactionExists(theft.Hash.GetBytes()) {
		t.Fatal("the lane kept a reveal outside its window pooled")
	}
	freshMainPool(t, theft)
	if kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{theft}, tip+1); len(kept) != 0 {
		t.Fatal("the producer's filter kept a reveal outside its window")
	}
}
