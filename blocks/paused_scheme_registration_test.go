package blocks

import (
	"github.com/qwid-org/qwid-node/internal/testkeys"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// A paused scheme is paused because it is presumed broken: whoever can forge
// its signatures can sign as anyone whose key of that scheme is published, and
// a registered key IS published. So a signature under the paused scheme must
// authorise nothing a forger could produce against a registered key.
//
// The stranded-identity escape hatch (incident 2026-09-08) broke that: a pure
// registration of a key in a slot the sender did not yet hold, signed with the
// paused primary, was admitted. The attacker encloses its OWN spare key, names
// the victim, forges the victim's primary signature, and from then on signs
// with the live spare as the victim.

// secondaryKey generates a key of the secondary scheme. Its address is the one
// it derives; whose identity it serves is decided by registration.
func secondaryKey(t *testing.T) stageBKey {
	t.Helper()
	var k stageBKey
	if err := k.s.Init(common.SigName2(), nil); err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	var err error
	if k.pub, err = k.s.GenerateKeyPair(); err != nil {
		t.Fatal(err)
	}
	if k.addr, err = testkeys.ID(k.pub, false); err != nil {
		t.Fatal(err)
	}
	k.scheme = common.SigName2()
	return k
}

// enclosed is k's public key naming identity, as a registration carries it.
func enclosed(t *testing.T, k stageBKey, identity common.Address, primary bool) common.PubKey {
	t.Helper()
	var pk common.PubKey
	// A key of a named scheme (schemeKey, retiredKey) keeps its name; any
	// other is of the process's scheme of the slot it is enclosed for.
	scheme := k.scheme
	if scheme == "" {
		scheme = testkeys.SchemeOf(primary)
	}
	if err := pk.Init(scheme, primary, k.pub, identity); err != nil {
		t.Fatal(err)
	}
	pk.Address = k.addr
	return pk
}

// pureRegistration encloses pk in a transaction from identity to itself, with
// no amount and no data, signed with signer in the given slot.
func pureRegistration(t *testing.T, identity common.Address, pk common.PubKey, signer stageBKey, signPrimary bool) transactionsDefinition.Transaction {
	t.Helper()
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: identity, SendingTime: 1, Nonce: 7},
		TxData:  transactionsDefinition.TxData{Recipient: identity, Pubkey: pk},
		Height:  common.GetHeight(), GasPrice: 1,
	}
	tx.GasUsage = tx.GasUsageEstimate() // what wallets declare
	signIn(t, &tx, signer, signPrimary)
	return tx
}

func signIn(t *testing.T, tx *transactionsDefinition.Transaction, signer stageBKey, primary bool) {
	t.Helper()
	signInAs(t, tx, signer, primary, common.KindTx)
}

// signInAs signs tx in the given slot over SigningMessage(kind, hash).
func signInAs(t *testing.T, tx *transactionsDefinition.Transaction, signer stageBKey, primary bool, kind string) {
	t.Helper()
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	msg, err := common.SigningMessage(kind, tx.Hash.GetBytes())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := signer.s.Sign(msg)
	if err != nil {
		t.Fatal(err)
	}
	flag := byte(1)
	if primary {
		flag = 0
	}
	sig, err := common.GetSignatureFromBytes(append([]byte{flag}, raw...), signer.addr)
	if err != nil {
		t.Fatal(err)
	}
	tx.Signature = sig
}

func registerKey(t *testing.T, pk common.PubKey) {
	t.Helper()
	if err := registerPubKeyAtHeight(pk, 0, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
}

const primaryPaused, secondaryLive = true, false

// The attack. In the test the "forged" primary signature is made with the
// victim's real key — exactly what a forger of the broken scheme produces.
func TestPausedPrimaryCannotAttachAForeignSpare(t *testing.T) {
	victim := primaryOnlyStageBKey(t)
	attacker := secondaryKey(t)

	hijack := vouchedBy(t, victim.addr, attacker, false, victim, true)
	if hijack.Verify(common.SigName(), common.SigName2(), primaryPaused, secondaryLive) {
		t.Fatal("a signature under the PAUSED primary attached a foreign spare key to the victim's identity")
	}
}

// Outside a pause the same transaction is the legitimate way an identity adds
// its spare: authorised by a key already registered to it.
func TestLivePrimaryAuthorisesTheSpare(t *testing.T) {
	owner := primaryOnlyStageBKey(t)
	spare := secondaryKey(t)

	reg := vouchedBy(t, owner.addr, spare, false, owner, true)
	if !reg.Verify(common.SigName(), common.SigName2(), false, true) {
		t.Fatal("the live primary could not register the identity's spare")
	}
}

// A forger of the paused scheme must not even be able to re-register the
// victim's own published key: harmless as a binding, but every such
// transaction burns the victim's gas.
func TestPausedPrimaryCannotReRegisterAPublishedKey(t *testing.T) {
	victim := primaryOnlyStageBKey(t)
	again := pureRegistration(t, victim.addr, enclosed(t, victim, victim.addr, true), victim, true)
	if again.Verify(common.SigName(), common.SigName2(), primaryPaused, secondaryLive) {
		t.Fatal("a paused-scheme signature over an already published key was admitted")
	}
}

// An account whose first key's scheme is paused opens with its other key
// (stage 2B): the address commits to both, so no pause exemption is needed.
// The self-registration of a key the address hashed to, which a pause used to
// exempt, is gone (KEYS-02).
func TestPausedPrimaryAccountOpensWithItsSecondKey(t *testing.T) {
	o := newOpeningIdentity(t)
	reg := o.opening(t, o.k2, false, o.k1.addr, nil, 1)
	if !reg.Verify(common.SigName(), common.SigName2(), primaryPaused, secondaryLive) {
		t.Fatal("an account could not open with its second key while the primary is paused")
	}
	k := freshPrimaryKey(t)
	pure := pureRegistration(t, k.addr, enclosed(t, k, k.addr, true), k, true)
	if pure.Verify(common.SigName(), common.SigName2(), primaryPaused, secondaryLive) {
		t.Fatal("a paused scheme's key registered itself")
	}
}

// Every identity must hold BOTH keys before it can do anything but register
// them, so that when one scheme breaks a second, independent key exists to
// authorise the replacement — no identity is left with only a forgeable key.
func TestTransactionsRequireBothKeys(t *testing.T) {
	owner := primaryOnlyStageBKey(t)
	fund(owner.addr)

	transfer := signedTx(t, owner, testAddress(0x55), 1, common.GetHeight(), 3)
	if verifyNow(transfer) {
		t.Fatal("an identity holding only its primary key sent a transfer")
	}

	spare := secondaryKey(t)
	registerKey(t, enclosed(t, spare, owner.addr, false))
	if !verifyNow(transfer) {
		t.Fatal("an identity holding both keys could not send a transfer")
	}
}

// A key may still ride along a transfer, but the transfer itself is subject to
// the rule: registering the spare is a pure registration.
func TestSpareCannotRideAlongTheFirstTransfer(t *testing.T) {
	owner := primaryOnlyStageBKey(t)
	fund(owner.addr)
	spare := secondaryKey(t)

	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: owner.addr, SendingTime: 1, Nonce: 9},
		TxData:  transactionsDefinition.TxData{Recipient: testAddress(0x56), Amount: 1, Pubkey: enclosed(t, spare, owner.addr, false)},
		Height:  common.GetHeight(), GasPrice: 1, GasUsage: 1_000_000,
	}
	signIn(t, &tx, owner, true)
	if verifyNow(tx) {
		t.Fatal("a transfer from an identity without its spare was admitted because it carried the spare")
	}
}

// A replacement scheme has to be authorised by the identity's other key. With
// both keys held that is always possible: the spare signs for the new primary.
func TestSpareAuthorisesReplacementPrimary(t *testing.T) {
	owner := registeredStageBKey(t)
	if owner.spare == nil {
		t.Fatal("registeredStageBKey must register both keys")
	}
	// A second key of the primary scheme stands in for the replacement's key:
	// what matters is that it is new and is vouched for by the spare.
	var next stageBKey
	if err := next.s.Init(common.SigName(), nil); err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	var err error
	if next.pub, err = next.s.GenerateKeyPair(); err != nil {
		t.Fatal(err)
	}
	if next.addr, err = testkeys.ID(next.pub, true); err != nil {
		t.Fatal(err)
	}
	if _, err := oqs.PubKeyLength(common.SigName2()); err != nil {
		t.Skip(err)
	}
	reg := vouchedBy(t, owner.addr, next, true, *owner.spare, false)
	if !reg.Verify(common.SigName(), common.SigName2(), primaryPaused, secondaryLive) {
		t.Fatal("the live spare could not authorise a new primary key while the primary is paused")
	}
}
