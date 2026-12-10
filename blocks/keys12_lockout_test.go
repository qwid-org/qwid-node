package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// The reviewer's three lockout probes (review-final/keys12.md F1, F2),
// inverted: they assert that the lockout does not happen.

// F1: after the owner's first bind lapsed unrevealed, an outsider replays the
// owner's exact bind in the epoch's tail and opens the next epoch with a junk
// bind. The replay is not stored, so the owner's bind of the same payload in
// the next window is, and its reveal counts - round after round.
func TestReplayedBindInEpochTailLocksNobodyOut(t *testing.T) {
	common.SetConsensusRulesForTest(t, common.ConsensusRulesV2) // KEYS-12 is a v2 rule
	defer account.TakeWriterForTest()()

	f := newRecoveryFixture(t)
	tag, _ := common.RecoveryTag(f.secret)
	o := int64(1000)
	if !f.bindAt(t, f.secret, f.newKey.addr, o) { // epoch o; its reveal never lands
		t.Fatal("setup: the first bind was not stored")
	}
	account.PruneRecoveryBinds(o + epochX + 1)
	e, last := o, o
	for round := byte(0); round < 3; round++ {
		plant := last + epochX + 2 // the outsider replays the owner's bind once its copy is pruned
		if plant < e+epochW || plant >= e+epochW+epochX {
			t.Fatalf("round %d: setup: replay %d not in the tail of epoch %d", round, plant, e)
		}
		if f.bindAt(t, f.secret, f.newKey.addr, plant) {
			t.Errorf("round %d: the replay in the epoch's tail was stored", round)
		}
		e += epochW + epochX
		if !f.bindPayloadAt(t, tag, [32]byte{0xEE, round}, e) {
			t.Fatalf("round %d: setup: the junk bind was not stored", round)
		}
		if _, h := epochOf(f.owner.addr); h != e {
			t.Fatalf("round %d: the junk bind opened no epoch at %d (%d)", round, e, h)
		}
		last = e + epochW/2
		if !f.bindAt(t, f.secret, f.newKey.addr, last) {
			t.Errorf("round %d: the owner's bind in the window was not stored", round)
		}
		atTip(t, last+epochD-1)
		if err := revealVerdict(t, f.reveal(t, f.secret, f.newKey, f.newKey)); err != nil {
			t.Fatalf("round %d: the owner's reveal was refused: %v", round, err)
		}
		account.PruneRecoveryBinds(last + epochX + 1) // it lapses again
	}
}

// F2: a bind in the epoch's tail is not stored, so the owner's bind of the
// same payload once the epoch has run its course is stored, starts the next
// epoch and counts. A repeat of a stored bind starts no epoch: the window's
// last bind is stored until the end of the block a new epoch can start, and a
// repeat of it there leaves the running epoch alone.
func TestRebindAfterTheEpochCounts(t *testing.T) {
	common.SetConsensusRulesForTest(t, common.ConsensusRulesV2) // KEYS-12 is a v2 rule
	defer account.TakeWriterForTest()()

	f := newRecoveryFixture(t)
	o := int64(1000)
	f.bindAt(t, f.secret, f.newKey.addr, o) // epoch o; its reveal never lands
	account.PruneRecoveryBinds(o + epochX + 1)
	if f.bindAt(t, f.secret, f.newKey.addr, o+epochX+100) {
		t.Error("a bind in the epoch's tail was stored")
	}
	end := o + epochW + epochX
	if !f.bindAt(t, f.secret, f.newKey.addr, end) {
		t.Error("the bind once the epoch had run its course was not stored")
	}
	if _, h := epochOf(f.owner.addr); h != end {
		t.Fatalf("the bind at %d started no epoch (%d)", end, h)
	}
	other := freshPrimaryKey(t)
	if !f.bindAt(t, f.secret, other.addr, end+epochW-1) {
		t.Fatal("setup: the window's last bind was not stored")
	}
	atTip(t, end+epochD-1)
	if err := revealVerdict(t, f.reveal(t, f.secret, f.newKey, f.newKey)); err != nil {
		t.Fatalf("the reveal was refused: %v", err)
	}

	if f.bindAt(t, f.secret, other.addr, end+epochW+epochX) {
		t.Fatal("setup: the repeat was stored")
	}
	if _, h := epochOf(f.owner.addr); h != end {
		t.Fatalf("a repeat that was not stored started an epoch at %d", h)
	}
}

// F1 and F2 through the block check, the producer filter and application
// (judgeBlock): the replay in the tail is accepted, pays its fee and is not
// stored, the owner's bind in the next window is stored and its reveal
// counts, and a repeat at the boundary starts no epoch.
func TestReplayedBindThroughBlockPath(t *testing.T) {
	common.SetConsensusRulesForTest(t, common.ConsensusRulesV2) // KEYS-12 is a v2 rule
	defer account.TakeWriterForTest()()

	f := newRecoveryFixture(t)
	owner, outsider := fundedPayer(t), fundedPayer(t)
	tag, _ := common.RecoveryTag(f.secret)
	payload, _ := common.RecoveryPayload(f.owner.addr, f.newKey.addr, f.next, f.secret)
	other := freshPrimaryKey(t)
	payload2, _ := common.RecoveryPayload(f.owner.addr, other.addr, f.next, f.secret)
	nonce := int64(0)
	block := func(h int64, payer stageBKey, pl [32]byte) transactionsDefinition.Transaction {
		t.Helper()
		atTip(t, h-1)
		nonce++
		tx := bindTx(t, payer, f.owner.addr, tag, pl, nonce)
		kept, err := judgeBlock(t, h, tx)
		if err != nil || len(kept) != 1 {
			t.Fatalf("bind at %d: check %v, producer kept %d", h, err, len(kept))
		}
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

	o := int64(1000)
	block(o, owner, payload) // epoch o; its reveal never lands
	account.PruneRecoveryBinds(o + epochX + 1)
	p := o + epochX + 2
	before := balance(outsider)
	replay := block(p, outsider, payload) // the outsider replays the owner's bind in the tail
	if stored(payload) != -1 {
		t.Errorf("the replay in the tail was stored at %d", stored(payload))
	}
	if fee, err := replay.CalcFee(); err != nil || fee <= 0 || balance(outsider) != before-fee {
		t.Errorf("the replay's payer %d -> %d, want its fee %d taken (%v)", before, balance(outsider), fee, err)
	}
	e := o + epochW + epochX
	block(e, outsider, [32]byte{0xEE}) // junk payload under the copied tag
	if _, h := epochOf(f.owner.addr); h != e {
		t.Fatalf("the junk bind opened no epoch (%d)", h)
	}
	block(e+1, owner, payload)
	if stored(payload) != e+1 {
		t.Errorf("the owner's bind in the window stored at %d, want %d", stored(payload), e+1)
	}
	block(e+epochW-1, owner, payload2) // the window's last bind
	atTip(t, e+1+epochD)
	if err := revealVerdict(t, f.reveal(t, f.secret, f.newKey, f.newKey)); err != nil {
		t.Fatalf("the owner's reveal was refused: %v", err)
	}

	block(e+epochW+epochX, outsider, payload2) // a repeat while the window's copy is stored
	if _, h := epochOf(f.owner.addr); h != e || stored(payload2) != e+epochW-1 {
		t.Fatalf("repeat at the boundary: epoch %d, stored %d; want %d, %d", h, stored(payload2), e, e+epochW-1)
	}
}
