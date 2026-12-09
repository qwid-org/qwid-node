package blocks

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Stage 2B, KEYS-03 and KEYS-02 (design sections 1, 2 and 5): an identity's
// address is IdentityAddress of its two key ids, so an opening registration -
// one key K and its partner's id P - opens only the address K and P make. A
// forged opening naming another spare opens another address.

// openingIdentity is a funded identity whose address commits to two unpublished
// keys: k1 of the primary scheme (slot 1) and k2 of the secondary (slot 2).
type openingIdentity struct {
	k1, k2 stageBKey
	id     common.Address
}

// freshKeyRegistry gives the test an empty key registry on a fresh database.
func freshKeyRegistry(t *testing.T) {
	t.Helper()
	withBalanceTestDB(t)
	saved := pubkeys.GlobalMerkleTree
	pubkeys.InitPermanentTrie()
	t.Cleanup(func() { pubkeys.GlobalMerkleTree = saved })
}

// pairIdentity is an identity of two fresh keys, in the current registry and
// accounts.
func pairIdentity(t *testing.T) openingIdentity {
	t.Helper()
	o := openingIdentity{k1: freshPrimaryKey(t), k2: secondaryKey(t)}
	o.id = common.IdentityAddress(o.k1.addr, o.k2.addr)
	return o
}

// newOpeningIdentity is a funded pairIdentity on an empty registry.
func newOpeningIdentity(t *testing.T) openingIdentity {
	t.Helper()
	freshKeyRegistry(t)
	o := pairIdentity(t)
	fund(o.id)
	return o
}

// opening is a commitment registration from the identity enclosing key (in
// the given slot) and naming partner, with recovery commitment rec if given,
// signed by key itself.
func (o openingIdentity) opening(t *testing.T, key stageBKey, primary bool, partner common.Address, rec *common.Address, nonce int64) transactionsDefinition.Transaction {
	t.Helper()
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: o.id, SendingTime: 1, Nonce: nonce},
		TxData:  transactionsDefinition.TxData{Pubkey: enclosed(t, key, o.id, primary)},
		Height:  common.GetHeight(), GasPrice: 1, GasUsage: 1_000_000,
	}
	var r []byte
	if rec != nil {
		r = rec.GetBytes()
	}
	tx.TxData.Recipient, tx.TxData.OptData = transactionsDefinition.CommitmentRegistration(partner, r)
	signIn(t, &tx, key, primary)
	return tx
}

// applyAt applies tx as block height applies it: keys first, then transfers.
func applyAt(t *testing.T, tx transactionsDefinition.Transaction, height int64) {
	defer account.TakeWriterForTest()()

	t.Helper()
	applyRegistration(t, tx, height)
	if err := ProcessTransaction(tx, height, 0); err != nil {
		t.Fatal(err)
	}
}

func verifyWith(tx transactionsDefinition.Transaction, primaryPaused, secondaryPaused bool) bool {
	return tx.Verify(common.SigName(), common.SigName2(), primaryPaused, secondaryPaused)
}

func commitmentOf(b byte) common.Address {
	c, _ := common.RecoveryCommitment(recoverySecret(b))
	return c
}

func TestOpeningNeedsTheAddressPartner(t *testing.T) {
	o := newOpeningIdentity(t)
	c := commitmentOf(5)

	if verifyWith(o.opening(t, o.k1, true, testAddress(0x55), &c, 1), false, false) {
		t.Fatal("an opening naming a partner the address does not commit to was accepted")
	}
	if verifyWith(o.opening(t, o.k1, true, o.k1.addr, &c, 2), false, false) {
		t.Fatal("an opening naming its own key as the partner was accepted")
	}
	for _, flags := range [][2]bool{{false, false}, {true, false}, {false, true}, {true, true}} {
		// A paused scheme's key opens carrying P only (fix round 1).
		r1, r2 := &c, &c
		if flags[0] {
			r1 = nil
		}
		if flags[1] {
			r2 = nil
		}
		if verifyWith(o.opening(t, o.k1, true, o.k2.addr, r1, 3), flags[0], flags[1]) == flags[0] {
			t.Fatalf("the first key with its partner was refused (pause flags %v)", flags)
		}
		if verifyWith(o.opening(t, o.k2, false, o.k1.addr, r2, 4), flags[0], flags[1]) == flags[1] {
			t.Fatalf("the second key with its partner was refused (pause flags %v)", flags)
		}
	}
	// Signed by another key than the one it encloses: no opening.
	wrongSigner := o.opening(t, o.k1, true, o.k2.addr, &c, 5)
	signIn(t, &wrongSigner, freshPrimaryKey(t), true)
	if verifyWith(wrongSigner, false, false) {
		t.Fatal("an opening not signed by its key was accepted")
	}
}

// The forger of the primary scheme sees the owner's opening, so it knows k1
// and can sign with it (in the test: with the real key). Its own spare does
// not make the owner's address; with the right partner its opening can only
// leave a recovery commitment that is pending and voided by the pause.
func TestForgedOpeningCannotChangeTheSpare(t *testing.T) {
	o := newOpeningIdentity(t)
	freshPolicyPools(t)
	forgerSpare := secondaryKey(t)
	cF := commitmentOf(6)

	if verifyWith(o.opening(t, o.k1, true, forgerSpare.addr, &cF, 1), false, false) {
		t.Fatal("a forged opening naming the forger's spare verified for the owner's address")
	}
	forged := o.opening(t, o.k1, true, o.k2.addr, &cF, 2)
	if !verifyWith(forged, false, false) {
		t.Fatal("setup: the forged opening with the address partner did not verify")
	}
	applyAt(t, forged, 100)
	acc := account.GetAccount(o.id.ByteValue, 0)
	if acc.SpareCommit != o.k2.addr.ByteValue {
		t.Fatalf("spare in force %x, want the address partner %x", acc.SpareCommit, o.k2.addr.ByteValue)
	}
	if acc.RecoveryCommit != ([common.AddressLength]byte{}) || acc.RecoveryPendingCommit != cF.ByteValue {
		t.Fatalf("the forger's recovery commitment is not merely pending: in force %x pending %x", acc.RecoveryCommit, acc.RecoveryPendingCommit)
	}
	pausePrimaryAt(t, 105)
	acc = account.GetAccount(o.id.ByteValue, 0)
	if acc.EffectiveSpareCommit(1<<40) != o.k2.addr.ByteValue || acc.EffectiveRecoveryCommit(1<<40) != ([common.AddressLength]byte{}) {
		t.Fatalf("after the pause: spare %x recovery %x", acc.EffectiveSpareCommit(1<<40), acc.EffectiveRecoveryCommit(1<<40))
	}
}

func TestOpeningRecoveryCommitmentIsPending(t *testing.T) {
	o := newOpeningIdentity(t)
	freshPolicyPools(t)
	c := commitmentOf(7)
	reg := o.opening(t, o.k1, true, o.k2.addr, &c, 1)
	applyAt(t, reg, 100)

	acc := account.GetAccount(o.id.ByteValue, 0)
	if acc.EffectiveSpareCommit(100) != o.k2.addr.ByteValue {
		t.Fatal("the address-proven spare is not in force at once")
	}
	if acc.EffectiveRecoveryCommit(100+common.RecoveryCommitMaturityBlocks-1) != ([common.AddressLength]byte{}) {
		t.Fatal("the opening's recovery commitment is in force before it matured")
	}
	if acc.EffectiveRecoveryCommit(100+common.RecoveryCommitMaturityBlocks) != c.ByteValue {
		t.Fatal("the opening's recovery commitment did not mature")
	}

	// A break before maturity voids C; the spare and the opening key stay.
	pausePrimaryAt(t, 105)
	acc = account.GetAccount(o.id.ByteValue, 0)
	if acc.EffectiveRecoveryCommit(1<<40) != ([common.AddressLength]byte{}) {
		t.Fatal("the break did not void the unmatured recovery commitment")
	}
	if acc.EffectiveSpareCommit(1<<40) != o.k2.addr.ByteValue {
		t.Fatal("the break cleared the address-proven spare")
	}
	if !mustRead(pubkeys.RegisteredAsOf(o.k1.addr.GetBytes(), 105)) {
		t.Fatal("the opening key was voided: an opening is never voidable")
	}
}

func TestTwoOpeningsLeaveTheAddressSpare(t *testing.T) {
	t.Run("same key, other recovery commitment, one block", func(t *testing.T) {
		for _, order := range []string{"owner first", "copy first"} {
			o := newOpeningIdentity(t)
			freshPolicyPools(t)
			cO, cF := commitmentOf(8), commitmentOf(9)
			owner := o.opening(t, o.k1, true, o.k2.addr, &cO, 1)
			copied := o.opening(t, o.k1, true, o.k2.addr, &cF, 2)
			txs := []transactionsDefinition.Transaction{owner, copied}
			if order == "copy first" {
				txs[0], txs[1] = txs[1], txs[0]
			}
			for _, tx := range txs {
				if !verifyWith(tx, false, false) {
					t.Fatalf("%s: setup: an opening did not verify against the parent", order)
				}
			}
			for _, tx := range txs {
				applyAt(t, tx, 100)
			}
			acc := account.GetAccount(o.id.ByteValue, 0)
			if acc.EffectiveSpareCommit(100) != o.k2.addr.ByteValue || acc.EffectiveSpareCommit(1<<40) != o.k2.addr.ByteValue {
				t.Fatalf("%s: the address spare is not the one in force", order)
			}
			if acc.RecoveryCommit != ([common.AddressLength]byte{}) {
				t.Fatalf("%s: a recovery commitment of an opening applied at once", order)
			}
		}
	})
	// Final fix wave N4: two openings of one identity with its two keys in
	// one block. Applied in turn, the second overwrote the spare with the id
	// of the key the first had just registered. One identity opens once per
	// block: the block check refuses the second, the producer filter holds it
	// back, pooled, until the first lands (stage 2C task 1, M-2); then it can
	// never verify (its key unregistered, the account open) and leaves the
	// pool (TestSecondOpeningWithTheOtherKeyLeavesThePool).
	t.Run("both keys, one block", func(t *testing.T) {
		o := newOpeningIdentity(t)
		freshPolicyPools(t)
		a := o.opening(t, o.k1, true, o.k2.addr, nil, 1)
		b := o.partnerOpening(t, false, 2)
		for _, tx := range []transactionsDefinition.Transaction{a, b} {
			if !verifyWith(tx, false, false) {
				t.Fatal("setup: an opening did not verify against the parent")
			}
		}
		last := parentAt(t, common.GetHeight())
		if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, a, b)...), last, nil, true, NoAttestationSettlement(last)); err == nil ||
			!strings.Contains(err.Error(), "opening") {
			t.Fatalf("a block with two openings of one identity was not refused for it: %v", err)
		}
		poolIt(t, a, b)
		kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{a, b}, common.GetHeight()+1)
		if len(kept) != 1 || kept[0].Hash != a.Hash {
			t.Fatalf("the producer filter kept %d openings of one identity, want the first only", len(kept))
		}
		if !pooledNow(b) {
			t.Fatal("the second opening of the identity was dropped before the first was known to land")
		}
		if _, _, err := CheckBlockTransfers(childOf(last, a.Hash), last, nil, true, NoAttestationSettlement(last)); err != nil {
			t.Fatalf("a block with one opening was refused: %v", err)
		}
		applyAt(t, a, 100)
		acc := account.GetAccount(o.id.ByteValue, 0)
		if s := acc.EffectiveSpareCommit(1 << 40); s != o.k2.addr.ByteValue {
			t.Fatalf("spare %x, want the address's other key %x", s, o.k2.addr.ByteValue)
		}
		if verifyWith(b, false, false) {
			t.Fatal("the second opening still verifies once the first applied")
		}
	})
	t.Run("a later opening is a pending change", func(t *testing.T) {
		o := newOpeningIdentity(t)
		freshPolicyPools(t)
		applyAt(t, o.opening(t, o.k1, true, o.k2.addr, nil, 1), 100)
		// The other key is not registered: it cannot carry a commitment change.
		if verifyWith(o.opening(t, o.k2, false, o.k1.addr, nil, 2), false, false) {
			t.Fatal("an opening after the account was opened, by an unregistered key, was accepted")
		}
		cF := commitmentOf(10)
		again := o.opening(t, o.k1, true, testAddress(0x66), &cF, 3)
		if !verifyWith(again, false, false) {
			t.Fatal("a commitment change by the registered key was refused")
		}
		applyAt(t, again, 101)
		acc := account.GetAccount(o.id.ByteValue, 0)
		if acc.EffectiveSpareCommit(101) != o.k2.addr.ByteValue {
			t.Fatal("a commitment change replaced the address spare at once")
		}
	})
}

// The pure self-registration of a first key is gone: an identity's first key
// arrives only through an opening.
func TestPureSelfRegistrationOfAFirstKeyIsRefused(t *testing.T) {
	freshKeyRegistry(t)
	k := freshPrimaryKey(t)
	fund(k.addr)
	reg := pureRegistration(t, k.addr, enclosed(t, k, k.addr, true), k, true)
	if verifyWith(reg, false, false) {
		t.Fatal("a pure self-registration of the key the address hashes to opened the account")
	}
	if verifyWith(reg, true, false) {
		t.Fatal("a pure self-registration opened the account under a pause")
	}

	o := newOpeningIdentity(t)
	pure := pureRegistration(t, o.id, enclosed(t, o.k1, o.id, true), o.k1, true)
	if verifyWith(pure, false, false) {
		t.Fatal("a pure registration of an address key opened the account")
	}
}

// KEYS-02, the old exemption's second case: the identity already holds a
// registered key K of the paused scheme, and the key D its address once
// hashed to is unregistered. A registration of D signed with K - what a
// forger of the paused scheme produces - verified with the pause cleared.
func TestPausedSchemeKeyOfAnIdentityWithAKeyIsRefused(t *testing.T) {
	freshKeyRegistry(t)
	d := freshPrimaryKey(t)
	id := d.addr // a legacy identity: the hash of D
	held := freshPrimaryKey(t)
	spare := secondaryKey(t)
	registerKey(t, enclosed(t, held, id, true))
	registerKey(t, enclosed(t, spare, id, false))
	fund(id)

	reg := pureRegistration(t, id, enclosed(t, d, id, true), held, true)
	if verifyWith(reg, primaryPaused, secondaryLive) {
		t.Fatal("a paused scheme's registered key vouched for the identity's address key")
	}
}

// Genesis can create an unopened account with an escrow or multisig policy.
// Its opening is never held (the spare would otherwise be pending and voided
// by a break) and pays no hold fee; it carries no recovery commitment, which
// a commitment change sets afterwards, held as usual.
func TestOpeningFromPolicyAccountIsNeverHeld(t *testing.T) {
	for _, policy := range []string{"escrow", "multisig"} {
		t.Run(policy, func(t *testing.T) {
			o := newOpeningIdentity(t)
			freshPolicyPools(t)
			if policy == "escrow" {
				withAccountPolicy(t, o.id, 10)
			} else {
				withAccountPolicy(t, o.id, 0, testAddress(0x71), testAddress(0x72))
			}
			c := commitmentOf(11)
			if verifyWith(o.opening(t, o.k1, true, o.k2.addr, &c, 1), false, false) {
				t.Fatal("an opening of a policy account carried a recovery commitment")
			}
			reg := o.opening(t, o.k1, true, o.k2.addr, nil, 2)
			if !verifyWith(reg, false, false) {
				t.Fatal("the opening of a policy account was refused")
			}
			if p := heldPoolOf(reg); p != heldNone {
				t.Fatalf("the opening would be held in pool %d", p)
			}
			if err := HeldTxRefusal(reg, nil); err != nil {
				t.Fatalf("the opening was asked for a hold fee: %v", err)
			}
			applyAt(t, reg, 100)
			if transactionsPool.PoolTxEscrow.HasTransaction(reg.Hash.GetBytes()) ||
				transactionsPool.PoolTxMultiSign.HasTransaction(reg.Hash.GetBytes()) {
				t.Fatal("the opening was held")
			}
			if spareCommitAt(o.id, 100) != o.k2.addr.ByteValue {
				t.Fatal("the opening's spare is not in force")
			}
			pausePrimaryAt(t, 105)
			if spareCommitAt(o.id, 1<<40) != o.k2.addr.ByteValue {
				t.Fatal("a break cleared the address-proven spare of a policy account")
			}
			if !mustRead(pubkeys.RegisteredAsOf(o.k1.addr.GetBytes(), 105)) {
				t.Fatal("the opening key of a policy account was voided")
			}
		})
	}
}

// Fix round 1, Important 1 (design sections 2 and 4): an opening never takes
// a key whose record names another identity as of the parent - voided or not.
// Its pause flags are off, so otherwise a forger of a paused scheme who had
// bound a victim's key to itself could keep it, or take a validator's key of
// that scheme by opening an address it made with it.
func TestOpeningCannotTakeAKeyBoundElsewhere(t *testing.T) {
	o := newOpeningIdentity(t)
	attacker := registeredStageBKey(t)
	fund(attacker.addr)
	if err := registerPubKey(enclosed(t, o.k1, attacker.addr, true), 50, 1, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	for _, flags := range [][2]bool{{false, false}, {true, false}} {
		if verifyWith(o.opening(t, o.k1, true, o.k2.addr, nil, 1), flags[0], flags[1]) {
			t.Fatalf("an opening took a key bound to another identity (pause flags %v)", flags)
		}
		if !verifyWith(o.opening(t, o.k2, false, o.k1.addr, nil, 2), flags[0], flags[1]) {
			t.Fatalf("the other key, bound to nothing, could not open (pause flags %v)", flags)
		}
	}
	// Voided by a break, the record still names the other identity.
	if err := pubkeys.RecordSchemeBreak(55, pubkeys.BothSlots); err != nil {
		t.Fatal(err)
	}
	if !mustRead(pubkeys.VoidedAsOf(o.k1.addr.GetBytes(), 60)) {
		t.Fatal("setup: the squatting registration was not voided")
	}
	if verifyWith(o.opening(t, o.k1, true, o.k2.addr, nil, 3), false, false) {
		t.Fatal("an opening took a key whose voided record names another identity")
	}
	requireKeyListsNameTheirOwner(t)
}

// A paused signer requires a live partner witness and cannot set a recovery commitment.
func TestPausedOpeningRequiresWitnessAndExcludesRecoveryCommitment(t *testing.T) {
	o := newOpeningIdentity(t)
	c := commitmentOf(7)
	if verifyWith(o.opening(t, o.k1, true, o.k2.addr, &c, 1), true, false) {
		t.Fatal("an opening by a paused primary key set a recovery commitment")
	}
	if verifyWith(o.opening(t, o.k1, true, o.k2.addr, nil, 2), true, false) {
		t.Fatal("an opening by a paused primary key carrying only P was accepted")
	}
	if !verifyWith(o.opening(t, o.k2, false, o.k1.addr, &c, 3), true, false) {
		t.Fatal("an opening by the live secondary key with C was refused")
	}
	if verifyWith(o.opening(t, o.k2, false, o.k1.addr, &c, 4), false, true) {
		t.Fatal("an opening by a paused secondary key set a recovery commitment")
	}
	if !verifyWith(o.opening(t, o.k1, true, o.k2.addr, &c, 5), false, true) {
		t.Fatal("an opening by the live primary key with C was refused")
	}
}

func (o openingIdentity) partnerOpening(t *testing.T, primary bool, nonce int64) transactionsDefinition.Transaction {
	t.Helper()
	signer, partner, flag := o.k1, o.k2, byte(1)
	if !primary {
		signer, partner, flag = o.k2, o.k1, 0
	}
	tx := o.opening(t, signer, primary, partner.addr, nil, nonce)
	msg, err := transactionsDefinition.OpeningPartnerMessage(tx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := partner.s.Sign(msg)
	if err != nil {
		t.Fatal(err)
	}
	tx.TxData.OptData = transactionsDefinition.OpeningPartnerData(partner.addr.GetBytes(), partner.pub, append([]byte{flag}, raw...))
	signIn(t, &tx, signer, primary)
	return tx
}

func TestOpeningPartnerConsentCoversFeeAndSlots(t *testing.T) {
	o := newOpeningIdentity(t)
	tx := o.partnerOpening(t, false, 9)
	if !verifyWith(tx, false, true) || verifyWith(tx, true, true) {
		t.Fatal("opening partner must use a live slot")
	}
	changedNonce := tx
	changedNonce.TxParam.Nonce++
	signIn(t, &changedNonce, o.k2, false)
	if verifyWith(changedNonce, false, true) {
		t.Fatal("partner consent was reused for a different nonce")
	}
	tx.GasPrice++
	signIn(t, &tx, o.k2, false)
	if verifyWith(tx, false, true) {
		t.Fatal("partner consent was reused for a different fee")
	}
}
