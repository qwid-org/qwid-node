package blocks

import (
	"github.com/qwid-org/qwid-node/internal/testkeys"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Stage 2B final review C1: an address reveal is for keys of schemes the chain
// RETIRED. An address with a key of a scheme in force opens with an opening
// registration, which is pause-exempt and fixed by the address. The reveal
// used to accept an in-force old key too, so a forger of that scheme who saw
// the victim's opening key in the mempool squatted it (vouched registration
// with a forged proof of possession), then opened the victim's account by an
// address reveal with its own key - never voidable - and its own commitments
// in force at once, also after the pause.

// squatThenAddressReveal is the review probe: the victim's opening key K1 is
// bound to the attacker's identity, and the attacker's address reveal from
// the victim's address names K1 as the old key, signed - as a forger would -
// with K1, registering the attacker's key x with the attacker's commitments.
func squatThenAddressReveal(t *testing.T, squat bool) (transactionsDefinition.Transaction, common.Address) {
	defer account.TakeWriterForTest()()

	setRecoveryFixtureHeight(t)
	t.Helper()
	freshKeyRegistry(t)
	v := identityAddressWallet(t)
	a := identityAddressWallet(t)
	x := identityAddressWallet(t)
	fund(v.MainAddress, a.MainAddress)
	ak := a.Account1.PublicKey
	ak.MainAddress = a.MainAddress
	registerKey(t, ak)
	if squat {
		// Stands for a vouched registration with a forged proof of possession.
		sq := v.Account1.PublicKey
		sq.MainAddress = a.MainAddress
		if err := registerPubKey(sq, 0, pubkeys.Slot1, common.SigName(), common.SigName2()); err != nil {
			t.Fatal(err)
		}
		if !mustRead(pubkeys.BoundElsewhereAsOf(v.Account1.Address, v.MainAddress, pubkeys.NoHeightLimit)) {
			t.Fatal("setup: K1 not bound elsewhere")
		}
	}
	newKey := x.Account1.PublicKey
	newKey.MainAddress = v.MainAddress
	spare, next := testAddress(0xA1), testAddress(0xA2)
	msg, err := common.AddressOpenMessage(v.MainAddress, newKey.Address, next, spare)
	if err != nil {
		t.Fatal(err)
	}
	scheme, oldPub, oldSig, err := v.SignWithAddressKey(msg, []string{v.SigName, v.SigName2}, false)
	if err != nil {
		t.Fatal(err)
	}
	oldID, _ := testkeys.ID(oldPub, true)
	if oldID.ByteValue != v.IdentityKeys[0].ByteValue {
		t.Fatal("setup: the old key is not K1")
	}
	opt := transactionsDefinition.BuildAddressRevealOptData(transactionsDefinition.AddressReveal{
		Next: next, Spare: spare, Partner: v.IdentityKeys[1], OldScheme: scheme, OldPub: oldPub, OldSig: oldSig})
	tag, _ := common.RecoveryTag(oldPub)
	payload, _ := common.AddressOpenPayload(v.MainAddress, newKey.Address, next, spare, oldPub)
	if !account.AddRecoveryBind(common.RecoveryBindKey(v.MainAddress, tag, payload), account.RecoveryBind{
		Identity: v.MainAddress.ByteValue, Payload: payload, Height: common.GetHeight() + 1 - common.RecoveryBindDelayBlocks}) {
		t.Fatal("bind not stored")
	}
	tx := transactionsDefinition.Transaction{
		TxParam:  transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: v.MainAddress, SendingTime: 1, Nonce: 21},
		TxData:   transactionsDefinition.TxData{Recipient: common.RecoveryRevealAddress, OptData: opt, Pubkey: newKey},
		Height:   common.GetHeight(),
		GasPrice: common.RecoveryRevealGasPrice,
	}
	tx.GasUsage = tx.GasUsageEstimate()
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	if err := tx.SignTx(x, true); err != nil {
		t.Fatal(err)
	}
	return tx, v.MainAddress
}

func TestAddressRevealRefusedForAKeyOfASchemeInForce(t *testing.T) {
	logger.InitLogger()
	for _, squat := range []bool{true, false} {
		for _, paused := range []bool{false, true} {
			tx, victim := squatThenAddressReveal(t, squat)
			if verifyWith(tx, paused, !paused) {
				t.Fatalf("squat=%v primary paused=%v: an address reveal with a key of a scheme in force verified", squat, paused)
			}
			// The reveal lane, the pool's protection and the post-block
			// pruning read reveals through RevealBindHeight: refused for good.
			if _, err := transactionsDefinition.RevealBindHeight(tx, pubkeys.NoHeightLimit); !transactionsDefinition.RevealCanNeverApply(err) {
				t.Fatalf("squat=%v primary paused=%v: the reveal lane does not refuse it for good: %v", squat, paused, err)
			}
			acc := account.GetAccount(victim.ByteValue, 0)
			if acc.HasCommitments() {
				t.Fatal("the victim's account got commitments")
			}
		}
	}
}

// Rule (b): a retired-scheme address whose old key is bound to another
// identity is not opened by revealing that key either - the squat is what
// would make the reveal a forger's tool.
func TestAddressRevealRefusedWhenTheOldKeyIsBoundElsewhere(t *testing.T) {
	logger.InitLogger()
	o := newAddressOpening(t)
	sq := enclosed(t, o.old, testAddress(0x77), true)
	// Bound while the retired scheme was the primary (stage 3E section 5:
	// a retired scheme's key has no in-force scheme of its length).
	if err := registerPubKey(sq, 0, pubkeys.Slot1, retiredTestScheme, common.SigName2()); err != nil {
		t.Fatal(err)
	}
	o.bind(t, o.old.pub, o.newKey.addr, common.RecoveryBindDelayBlocks)
	tx := o.reveal(t, o.old, o.oldSignature(t, o.old), o.newKey)
	if verifyNow(tx) {
		t.Fatal("an address reveal whose old key is bound to another identity verified")
	}
	if _, err := transactionsDefinition.RevealBindHeight(tx, pubkeys.NoHeightLimit); !transactionsDefinition.RevealCanNeverApply(err) {
		t.Fatalf("the reveal lane does not refuse it for good: %v", err)
	}
}

// The case the address reveal exists for still works: a key of a retired
// scheme opens its address, and the reveal applies.
func TestAddressRevealOfARetiredSchemeStillApplies(t *testing.T) {
	logger.InitLogger()
	o := newAddressOpening(t)
	if mustRead(pubkeys.SchemeRetiredAsOf(o.scheme, pubkeys.NoHeightLimit)) == false ||
		o.scheme == common.SigName() || o.scheme == common.SigName2() {
		t.Fatal("setup: the fixture's old scheme is not a retired one")
	}
	o.bind(t, o.old.pub, o.newKey.addr, common.RecoveryBindDelayBlocks)
	tx := o.reveal(t, o.old, o.oldSignature(t, o.old), o.newKey)
	for _, paused := range []bool{false, true} {
		if !tx.Verify(common.SigName(), common.SigName2(), paused, !paused) {
			t.Fatalf("primary paused=%v: a retired-scheme address reveal was refused", paused)
		}
	}
	if _, err := transactionsDefinition.RevealBindHeight(tx, pubkeys.NoHeightLimit); err != nil {
		t.Fatalf("the reveal lane refuses a retired-scheme address reveal: %v", err)
	}
	applyAt(t, tx, common.GetHeight()+1)
	acc := account.GetAccount(o.id.ByteValue, 0)
	if acc.SpareCommit != o.spare.ByteValue || acc.RecoveryCommit != o.next.ByteValue {
		t.Fatal("the retired-scheme opening did not install its commitments")
	}
	rec, err := pubkeys.LoadPubKey(o.newKey.addr.GetBytes())
	if err != nil || rec.MainAddress.ByteValue != o.id.ByteValue {
		t.Fatalf("the new key was not registered for the identity: %v", err)
	}
}
