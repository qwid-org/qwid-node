package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// KEYS-12 review F6: the bind epoch judged on the block path - the
// validators' check and the producer against application, where a commitment
// settles from escrow or multisig, a scheme break voids one, or one matures at
// the block's own height, with a bind and a reveal around each.

// keys12Chain judges each block as validators and the producer do on the same
// parent - CheckBlockTransfers and FilterUnbuildableTransactions, which must
// agree - and applies what the producer kept as block application does after
// its check (checkBlockAndTransferFunds): ProcessBlockPubKey,
// ProcessBlockTransfers (the transactions in block order, a multisig
// settlement at its approval, the escrow settlement last) and
// endOfBlockMaintenance (binds pruned, a scheme break). Empty blocks between
// two heights are elided: the parent of a block at h is the last block
// numbered h-1. The block mints nothing; rewards are not judged here.
type keys12Chain struct{ last Block }

func newKeys12Chain(t *testing.T) *keys12Chain {
	t.Helper()
	return &keys12Chain{last: parentAt(t, common.GetHeight())}
}

// at puts the tip below h: transactions built next carry h-1.
func (c *keys12Chain) at(t *testing.T, h int64) {
	t.Helper()
	atTip(t, h-1)
}

func (c *keys12Chain) block(t *testing.T, h int64, txs ...transactionsDefinition.Transaction) ([]transactionsDefinition.Transaction, error) {
	t.Helper()
	return c.blockWith(t, h, c.last.BaseBlock.BaseHeader.Encryption1, txs...)
}

// blockWith is block with the primary slot's config enc1 in the header.
func (c *keys12Chain) blockWith(t *testing.T, h int64, enc1 []byte, txs ...transactionsDefinition.Transaction) ([]transactionsDefinition.Transaction, error) {
	t.Helper()
	next, kept, checkErr := c.judge(t, h, enc1, txs...)
	last := c.last
	last.BaseBlock.BaseHeader.Height = h - 1
	var s AttestationSettlement
	if err := ProcessBlockPubKey(next, last); err != nil {
		t.Fatalf("block %d: the accepted block fails registering its keys: %v", h, err)
	}
	if _, err := ProcessBlockTransfers(next, last, s, nil); err != nil {
		t.Fatalf("block %d: the accepted block fails at application: %v", h, err)
	}
	endOfBlockMaintenance(next, last)
	c.last = next
	return kept, checkErr
}

// judgeOnly is the check's and the producer's verdict on block h, which is
// not applied.
func (c *keys12Chain) judgeOnly(t *testing.T, h int64, txs ...transactionsDefinition.Transaction) ([]transactionsDefinition.Transaction, error) {
	t.Helper()
	_, kept, err := c.judge(t, h, c.last.BaseBlock.BaseHeader.Encryption1, txs...)
	return kept, err
}

// judge builds block h on the last block, judges txs as the check and the
// producer do (their verdicts must agree, and the check must pass the
// producer's block) and returns that block, what the producer kept and the
// check's verdict on txs. The block mints nothing (a zero settlement).
func (c *keys12Chain) judge(t *testing.T, h int64, enc1 []byte, txs ...transactionsDefinition.Transaction) (Block, []transactionsDefinition.Transaction, error) {
	t.Helper()
	atTip(t, h-1)
	last := c.last
	last.BaseBlock.BaseHeader.Height = h - 1
	next := Block{BaseBlock: BaseBlock{
		BaseHeader: BaseHeader{
			Height:           h,
			DelegatedAccount: common.GetDelegatedAccountAddress(1),
			Encryption1:      enc1,
			Encryption2:      last.BaseBlock.BaseHeader.Encryption2,
		},
		Supply: last.GetBlockSupply(),
	}}
	var s AttestationSettlement
	check := func(list []transactionsDefinition.Transaction) error {
		freshMainPool(t)
		next.TransactionsHashes = pooled(t, list...)
		_, _, err := CheckBlockTransfers(next, last, nil, true, s)
		return err
	}
	checkErr := check(txs)
	freshMainPool(t, txs...)
	kept := FilterUnbuildableTransactions(txs, h)
	if (checkErr == nil) != (len(kept) == len(txs)) {
		t.Fatalf("block %d: the check says %v, the producer keeps %d of %d", h, checkErr, len(kept), len(txs))
	}
	if err := check(kept); err != nil {
		t.Fatalf("block %d: the block the producer builds is refused: %v", h, err)
	}
	return next, kept, checkErr
}

// apply is block for a block that must be accepted whole.
func (c *keys12Chain) apply(t *testing.T, h int64, txs ...transactionsDefinition.Transaction) {
	t.Helper()
	if kept, err := c.block(t, h, txs...); err != nil || len(kept) != len(txs) {
		t.Fatalf("block %d refused: %v (the producer kept %d of %d)", h, err, len(kept), len(txs))
	}
}

// pausedPrimary is the primary slot's config with the scheme paused: a block
// carrying it breaks slot 1 (brokenSlots).
func pausedPrimary(t *testing.T) []byte {
	t.Helper()
	b, err := oqs.GenerateBytesFromParams(common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), true)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// heldCommitmentChange is owner's commitment change to (its spare, c), paying
// the hold its account's policy asks (RequiredHoldFee).
func heldCommitmentChange(t *testing.T, owner stageBKey, c common.Address, nonce int64) transactionsDefinition.Transaction {
	t.Helper()
	reg := pureRegistration(t, owner.addr, enclosed(t, owner, owner.addr, true), owner, true)
	reg.TxParam.Nonce = nonce
	reg.TxData.Recipient, reg.TxData.OptData = transactionsDefinition.CommitmentRegistration(owner.spare.addr, c.GetBytes())
	hold := transactionsDefinition.RequiredHoldFee(reg, account.GetAccount(owner.addr.ByteValue, 0))
	if hold <= 0 {
		t.Fatal("setup: the commitment change is not held")
	}
	if err := transactionsDefinition.ApplyHoldFee(&reg, hold); err != nil {
		t.Fatal(err)
	}
	signIn(t, &reg, owner, true)
	return reg
}

// commitmentApproval is signer's approval of the held change main.
func commitmentApproval(t *testing.T, signer stageBKey, main transactionsDefinition.Transaction, nonce int64) transactionsDefinition.Transaction {
	t.Helper()
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: signer.addr, SendingTime: 1, Nonce: nonce, MultiSignTx: main.Hash},
		TxData:  transactionsDefinition.TxData{Recipient: main.TxData.Recipient},
		Height:  common.GetHeight(), GasPrice: 1, GasUsage: 1_000_000,
	}
	signer.sign(t, &tx)
	return tx
}

func keys12BindStored(f recoveryFixture, secret []byte, newKey common.Address) bool {
	tag, _ := common.RecoveryTag(secret)
	payload, _ := common.RecoveryPayload(f.owner.addr, newKey, f.next, secret)
	_, ok := account.GetRecoveryBind(common.RecoveryBindKey(f.owner.addr, tag, payload))
	return ok
}

// A commitment change held in escrow settles at the end of the block its
// delay ends in, after that block's transactions: a bind in that block judged
// by the epoch in force (here in its tail: not stored) and a reveal of the
// commitment in force apply as the check judged them, and the settled change
// is pending from that block.
func TestKeys12EscrowSettlementOnBlockPath(t *testing.T) {
	common.SetConsensusRulesForTest(t, common.ConsensusRulesV2) // KEYS-12 is a v2 rule
	defer account.TakeWriterForTest()()
	t.Cleanup(account.SnapshotStateForTest())

	f := newRecoveryFixture(t)
	payer := fundedPayer(t)
	freshPolicyPools(t)
	withAccountPolicy(t, f.owner.addr, epochD)
	c := newKeys12Chain(t)

	a := common.GetHeight() + 1
	c.at(t, a)
	c3 := commitOf(t, recoverySecret(5))
	change := heldCommitmentChange(t, f.owner, c3, 21)
	c.apply(t, a, f.fixtureBindTx(t, payer, f.secret, f.newKey.addr, 1), change)
	if !transactionsPool.PoolTxEscrow.HasTransaction(change.Hash.GetBytes()) {
		t.Fatal("setup: the commitment change is not held in escrow")
	}
	if ce, h := epochOf(f.owner.addr); ce != commitOf(t, f.secret).ByteValue || h != a {
		t.Fatalf("setup: epoch (%x, %d), want the bind's at %d", ce, h, a)
	}

	s := a + epochD // the delay ends and the bind has matured
	c.at(t, s)
	late := freshPrimaryKey(t)
	c.apply(t, s, f.fixtureBindTx(t, payer, f.secret, late.addr, 2), f.reveal(t, f.secret, f.newKey, f.newKey))
	acc := account.GetAccount(f.owner.addr.ByteValue, s)
	if transactionsPool.PoolTxEscrow.HasTransaction(change.Hash.GetBytes()) || acc.RecoveryPendingCommit != c3.ByteValue || acc.RecoveryPendingHeight != s {
		t.Fatalf("the escrow did not settle at %d: pending %x from %d", s, acc.RecoveryPendingCommit, acc.RecoveryPendingHeight)
	}
	if acc.RecoveryCommit != f.next.ByteValue {
		t.Fatal("the reveal did not apply")
	}
	if keys12BindStored(f, f.secret, late.addr) {
		t.Fatal("a bind in the epoch's tail was stored")
	}

	// The reveal installed f.next; a bind of it in the next block starts its
	// epoch, the settled change still pending.
	c.at(t, s+1)
	c.apply(t, s+1, f.fixtureBindTx(t, payer, recoverySecret(2), freshPrimaryKey(t).addr, 3))
	if ce, h := epochOf(f.owner.addr); ce != f.next.ByteValue || h != s+1 {
		t.Fatalf("epoch (%x, %d) after the settlement, want the new commitment's at %d", ce, h, s+1)
	}
}

// A multisig account's commitment change settles at its approval, inside the
// transaction loop, through the real approval flow; a pending commitment
// maturing at that block goes in force first. A bind of the maturing
// commitment in the same block, before or after the approval, starts its
// epoch, and the reveal D blocks later counts.
func TestKeys12MultisigSettlementOnBlockPath(t *testing.T) {
	common.SetConsensusRulesForTest(t, common.ConsensusRulesV2) // KEYS-12 is a v2 rule
	for _, approvalFirst := range []bool{false, true} {
		name := "bind before the approval"
		if approvalFirst {
			name = "approval before the bind"
		}
		t.Run(name, func(t *testing.T) {
			defer account.TakeWriterForTest()()
			t.Cleanup(account.SnapshotStateForTest())

			f := newRecoveryFixture(t)
			payer, signer := fundedPayer(t), fundedPayer(t)
			freshPolicyPools(t)
			withAccountPolicy(t, f.owner.addr, 0, signer.addr)
			c := newKeys12Chain(t)
			a := common.GetHeight() + 1
			s := a + 5
			s2 := recoverySecret(6)
			if err := account.SetAccountCommitments(f.owner.addr.ByteValue, [common.AddressLength]byte{}, commitOf(t, s2).ByteValue, s-common.RecoveryCommitMaturityBlocks, false); err != nil {
				t.Fatal(err)
			}

			c.at(t, a)
			c3 := commitOf(t, recoverySecret(5))
			change := heldCommitmentChange(t, f.owner, c3, 21)
			c.apply(t, a, change)
			if !transactionsPool.PoolTxMultiSign.HasTransaction(change.Hash.GetBytes()) {
				t.Fatal("setup: the commitment change does not await approval")
			}

			c.at(t, s)
			bind := f.fixtureBindTx(t, payer, s2, f.newKey.addr, 1)
			approval := commitmentApproval(t, signer, change, 2)
			if approvalFirst {
				c.apply(t, s, approval, bind)
			} else {
				c.apply(t, s, bind, approval)
			}
			acc := account.GetAccount(f.owner.addr.ByteValue, s)
			if transactionsPool.PoolTxMultiSign.HasTransaction(change.Hash.GetBytes()) || acc.RecoveryPendingCommit != c3.ByteValue || acc.RecoveryPendingHeight != s {
				t.Fatalf("the approval did not settle the change at %d: pending %x from %d", s, acc.RecoveryPendingCommit, acc.RecoveryPendingHeight)
			}
			if acc.RecoveryCommit != commitOf(t, s2).ByteValue {
				t.Fatal("the commitment maturing at the block is not in force")
			}
			if ce, h := epochOf(f.owner.addr); ce != commitOf(t, s2).ByteValue || h != s {
				t.Fatalf("epoch (%x, %d), want the bind's at %d", ce, h, s)
			}

			c.at(t, s+epochD)
			late := freshPrimaryKey(t)
			c.apply(t, s+epochD, f.fixtureBindTx(t, payer, s2, late.addr, 3), f.reveal(t, s2, f.newKey, f.newKey))
			if account.GetAccount(f.owner.addr.ByteValue, 0).RecoveryCommit != f.next.ByteValue {
				t.Fatal("the reveal did not apply")
			}
			if keys12BindStored(f, s2, late.addr) {
				t.Fatal("a bind in the epoch's tail was stored")
			}
		})
	}
}

// A block that pauses the live primary voids, after its transactions, the
// pending commitment and a commitment change held in escrow: a bind of the
// pending commitment in that block is stored and moves no epoch, the reveal of
// the commitment in force in the next block applies, and the voided change
// never settles.
func TestKeys12SchemeBreakOnBlockPath(t *testing.T) {
	common.SetConsensusRulesForTest(t, common.ConsensusRulesV2) // KEYS-12 is a v2 rule
	defer account.TakeWriterForTest()()
	t.Cleanup(account.SnapshotStateForTest())

	f := newRecoveryFixture(t)
	payer, other := fundedPayer(t), fundedPayer(t)
	freshPolicyPools(t)
	withAccountPolicy(t, other.addr, epochD+10) // due after the break
	c := newKeys12Chain(t)
	a := common.GetHeight() + 1
	s2 := recoverySecret(6)
	if err := account.SetAccountCommitments(f.owner.addr.ByteValue, [common.AddressLength]byte{}, commitOf(t, s2).ByteValue, a-5, false); err != nil {
		t.Fatal(err)
	}

	c.at(t, a)
	held := heldCommitmentChange(t, other, commitOf(t, recoverySecret(7)), 31)
	c.apply(t, a, f.fixtureBindTx(t, payer, f.secret, f.newKey.addr, 1), held)
	if !transactionsPool.PoolTxEscrow.HasTransaction(held.Hash.GetBytes()) {
		t.Fatal("setup: the other identity's change is not held in escrow")
	}

	b := a + epochD - 1
	c.at(t, b)
	t.Cleanup(func() {
		if err := trimSchemeRecordsAbove(b - 1); err != nil {
			t.Error(err)
		}
	})
	key2 := freshPrimaryKey(t)
	if kept, err := c.blockWith(t, b, pausedPrimary(t), f.fixtureBindTx(t, payer, s2, key2.addr, 2)); err != nil || len(kept) != 1 {
		t.Fatalf("break block refused: %v (kept %d)", err, len(kept))
	}
	acc := account.GetAccount(f.owner.addr.ByteValue, 0)
	if acc.RecoveryPendingCommit != ([common.AddressLength]byte{}) {
		t.Fatal("the break did not void the pending commitment")
	}
	if !keys12BindStored(f, s2, key2.addr) {
		t.Fatal("a bind of the pending commitment was not stored")
	}
	if ce, h := epochOf(f.owner.addr); ce != commitOf(t, f.secret).ByteValue || h != a {
		t.Fatalf("epoch (%x, %d) after the break, want the commitment in force's at %d", ce, h, a)
	}
	if transactionsPool.PoolTxEscrow.HasTransaction(held.Hash.GetBytes()) {
		t.Fatal("the change held in escrow outlived the break")
	}

	c.at(t, a+epochD)
	c.apply(t, a+epochD, f.reveal(t, f.secret, f.newKey, f.newKey))
	if account.GetAccount(f.owner.addr.ByteValue, 0).RecoveryCommit != f.next.ByteValue {
		t.Fatal("the reveal after the break did not apply")
	}
	c.at(t, a+epochD+10)
	c.apply(t, a+epochD+10) // past the voided change's delay: the escrow settles what it holds
	if got := account.GetAccount(other.addr.ByteValue, 0); got.RecoveryPendingCommit != ([common.AddressLength]byte{}) || got.SparePendingCommit != ([common.AddressLength]byte{}) {
		t.Fatal("a change voided by the break settled")
	}
}

// A pending commitment matures at the block's own height: the check, the
// producer and application all judge that block's binds and reveals by the new
// commitment. A reveal of the old one and a reveal whose bind was made while
// the new one was pending are refused; a bind of the new one starts its
// epoch, and its reveal D blocks later counts.
func TestKeys12MaturityAtBlockOnBlockPath(t *testing.T) {
	common.SetConsensusRulesForTest(t, common.ConsensusRulesV2) // KEYS-12 is a v2 rule
	defer account.TakeWriterForTest()()
	t.Cleanup(account.SnapshotStateForTest())

	f := newRecoveryFixture(t)
	payer := fundedPayer(t)
	c := newKeys12Chain(t)
	a := common.GetHeight() + 1
	h := a + epochD
	s2 := recoverySecret(6)
	if err := account.SetAccountCommitments(f.owner.addr.ByteValue, [common.AddressLength]byte{}, commitOf(t, s2).ByteValue, h-common.RecoveryCommitMaturityBlocks, false); err != nil {
		t.Fatal(err)
	}

	c.at(t, a)
	early := freshPrimaryKey(t)
	c.apply(t, a, f.fixtureBindTx(t, payer, f.secret, f.newKey.addr, 1), f.fixtureBindTx(t, payer, s2, early.addr, 2))
	if ce, eh := epochOf(f.owner.addr); ce != commitOf(t, f.secret).ByteValue || eh != a {
		t.Fatalf("setup: epoch (%x, %d), want the old commitment's at %d", ce, eh, a)
	}
	if !keys12BindStored(f, s2, early.addr) {
		t.Fatal("setup: the bind made while the commitment was pending was not stored")
	}

	c.at(t, h)
	key3 := freshPrimaryKey(t)
	bind := f.fixtureBindTx(t, payer, s2, key3.addr, 3)
	oldReveal := f.reveal(t, f.secret, f.newKey, f.newKey)
	earlyReveal := f.reveal(t, s2, early, early)
	earlyReveal.TxParam.Nonce = 12
	signIn(t, &earlyReveal, early, true)
	for _, r := range []transactionsDefinition.Transaction{oldReveal, earlyReveal} {
		if err := revealVerdict(t, r); err == nil {
			t.Fatalf("a reveal of %x was accepted for the maturity block", r.Hash.GetBytes()[:8])
		}
		if kept, err := c.judgeOnly(t, h, r); err == nil || len(kept) != 0 {
			t.Fatalf("the check (%v) or the producer (kept %d) accepted a reveal for the maturity block", err, len(kept))
		}
	}
	kept, err := c.block(t, h, bind, oldReveal, earlyReveal)
	if err == nil || len(kept) != 1 || kept[0].Hash != bind.Hash {
		t.Fatalf("a reveal of the commitment that matured out, or of a bind made while its commitment was pending, was accepted: %v, kept %d", err, len(kept))
	}
	if ce, eh := epochOf(f.owner.addr); ce != commitOf(t, s2).ByteValue || eh != h {
		t.Fatalf("epoch (%x, %d), want the new commitment's at %d", ce, eh, h)
	}

	c.at(t, h+epochD)
	c.apply(t, h+epochD, f.reveal(t, s2, key3, key3))
	if account.GetAccount(f.owner.addr.ByteValue, 0).RecoveryCommit != f.next.ByteValue {
		t.Fatal("the reveal of the new commitment did not apply")
	}
}

// Review F1/F2 probe 3 on the full block path: the end-of-block prune runs
// as in a real chain (block p-1 prunes the owner's first copy). A replay in
// the epoch's tail is not stored and pays its fee; at e+W+X a repeat of the
// window's last copy, still stored during that block, starts no epoch; the
// block prunes it, and the owner's bind in the next block is stored and
// starts the new epoch.
func TestReplayedBindOnFullBlockPath(t *testing.T) {
	common.SetConsensusRulesForTest(t, common.ConsensusRulesV2) // KEYS-12 is a v2 rule
	defer account.TakeWriterForTest()()
	t.Cleanup(account.SnapshotStateForTest())

	f := newRecoveryFixture(t)
	owner, outsider := fundedPayer(t), fundedPayer(t)
	c := newKeys12Chain(t)
	tag, _ := common.RecoveryTag(f.secret)
	payload, _ := common.RecoveryPayload(f.owner.addr, f.newKey.addr, f.next, f.secret)
	payload2, _ := common.RecoveryPayload(f.owner.addr, freshPrimaryKey(t).addr, f.next, f.secret)
	nonce := int64(0)
	bindBlock := func(h int64, payer stageBKey, pl [32]byte) transactionsDefinition.Transaction {
		t.Helper()
		c.at(t, h)
		nonce++
		tx := bindTx(t, payer, f.owner.addr, tag, pl, nonce)
		c.apply(t, h, tx)
		return tx
	}
	stored := func(pl [32]byte) int64 {
		b, ok := account.GetRecoveryBind(common.RecoveryBindKey(f.owner.addr, tag, pl))
		if !ok {
			return -1
		}
		return b.Height
	}
	balance := func(k stageBKey) int64 { return account.GetAccount(k.addr.ByteValue, 0).Balance }

	o := common.GetHeight() + 1
	bindBlock(o, owner, payload) // epoch o; its reveal never lands
	p := o + epochX + 2
	c.at(t, p-1)
	c.apply(t, p-1)
	if stored(payload) != -1 {
		t.Fatal("setup: block p-1 did not prune the owner's first copy")
	}
	before := balance(outsider)
	replay := bindBlock(p, outsider, payload)
	if stored(payload) != -1 {
		t.Errorf("the replay in the tail was stored at %d", stored(payload))
	}
	if fee, err := replay.CalcFee(); err != nil || fee <= 0 || balance(outsider) != before-fee {
		t.Errorf("the replay's payer %d -> %d, want its fee %d taken (%v)", before, balance(outsider), fee, err)
	}
	e := o + epochW + epochX
	bindBlock(e, outsider, [32]byte{0xEE}) // junk payload under the copied tag
	if _, h := epochOf(f.owner.addr); h != e {
		t.Fatalf("the junk bind opened no epoch (%d)", h)
	}
	bindBlock(e+1, owner, payload)
	bindBlock(e+epochW-1, owner, payload2) // the window's last bind
	atTip(t, e+1+epochD)
	if err := revealVerdict(t, f.reveal(t, f.secret, f.newKey, f.newKey)); err != nil {
		t.Fatalf("the owner's reveal was refused: %v", err)
	}

	bindBlock(e+epochW+epochX, outsider, payload2) // a repeat while the window's copy is stored
	if _, h := epochOf(f.owner.addr); h != e {
		t.Fatalf("a repeat at the boundary moved the epoch to %d", h)
	}
	if stored(payload2) != -1 {
		t.Fatalf("the boundary block did not prune the window's copy (stored at %d)", stored(payload2))
	}
	bindBlock(e+epochW+epochX+1, owner, payload2)
	if _, h := epochOf(f.owner.addr); h != e+epochW+epochX+1 || stored(payload2) != h {
		t.Fatalf("the owner's bind after the boundary: epoch %d, stored %d", h, stored(payload2))
	}
}
