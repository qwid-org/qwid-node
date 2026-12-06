package blocks

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Stage 2B, KEYS-01 (design section 4): one key, one identity. A key id is
// bound to the first identity that registers it - a key record naming that
// identity exists, voided or not - and never moves. Every shape that
// registers a key refuses, as of the parent, a key bound to another identity,
// so a bound key never reaches block application; takeover is gone.

// requireKeyListsNameTheirOwner is the registry invariant: every entry of
// every identity's key list has a key record naming that identity. It walks
// all lists of the test registry (prefix BK), voided entries included.
func requireKeyListsNameTheirOwner(t *testing.T) {
	t.Helper()
	prefix := common.PubKeyBytesMerkleTrieDBPrefix[:]
	keys, err := pubkeys.GlobalMerkleTree.DB.LoadAllKeys(prefix)
	if err != nil {
		t.Fatalf("cannot walk the key lists: %v", err)
	}
	for _, k := range keys {
		if len(k) != len(prefix)+common.AddressLength {
			continue
		}
		var owner common.Address
		copy(owner.ByteValue[:], k[len(prefix):])
		entries, err := pubkeys.LoadAddresses(owner)
		if err != nil {
			t.Fatalf("cannot read the key list of %s: %v", owner.GetHex(), err)
		}
		for _, e := range entries {
			rec, err := pubkeys.LoadPubKey(e.GetBytes())
			if err != nil {
				t.Fatalf("key %s in the list of %s has no record: %v", e.GetHex(), owner.GetHex(), err)
			}
			if !bytes.Equal(rec.MainAddress.GetBytes(), owner.GetBytes()) {
				t.Fatalf("key %s in the list of %s has a record naming %s", e.GetHex(), owner.GetHex(), rec.MainAddress.GetHex())
			}
		}
	}
}

// boundShape is a registration of key into owner, built on a fresh registry,
// that verifies until key is bound to another identity.
type boundShape struct {
	owner      common.Address
	key        stageBKey
	keyPrimary bool
	tx         transactionsDefinition.Transaction
	flags      [][2]bool // pause flags (primary, secondary) it verifies under
	reveal     bool
	ready      func(t *testing.T) // what the shape needs once the key is bound (a bind)
}

func boundShapes() map[string]func(t *testing.T) boundShape {
	return map[string]func(t *testing.T) boundShape{
		"opening": func(t *testing.T) boundShape {
			o := newOpeningIdentity(t)
			return boundShape{owner: o.id, key: o.k1, keyPrimary: true,
				tx: o.opening(t, o.k1, true, o.k2.addr, nil, 1), flags: [][2]bool{{false, false}, {true, false}}}
		},
		"committed spare": func(t *testing.T) boundShape {
			owner := primaryOnlyStageBKey(t)
			fund(owner.addr)
			spare := secondaryKey(t)
			acc := account.Accounts.AllAccounts[owner.addr.ByteValue]
			acc.SpareCommit = spare.addr.ByteValue
			account.Accounts.AllAccounts[owner.addr.ByteValue] = acc
			return boundShape{owner: owner.addr, key: spare, keyPrimary: false,
				tx:    pureRegistration(t, owner.addr, enclosed(t, spare, owner.addr, false), spare, false),
				flags: [][2]bool{{false, false}, {primaryPaused, secondaryLive}}}
		},
		"recovery reveal": func(t *testing.T) boundShape {
			f := newRecoveryFixture(t)
			return boundShape{owner: f.owner.addr, key: f.newKey, keyPrimary: true, reveal: true,
				tx:    f.reveal(t, f.secret, f.newKey, f.newKey),
				flags: [][2]bool{{false, false}, {true, true}},
				ready: func(t *testing.T) { f.bindFor(t, f.secret, f.newKey.addr, common.RecoveryBindDelayBlocks) }}
		},
		"address reveal": func(t *testing.T) boundShape {
			o := newAddressOpening(t)
			return boundShape{owner: o.id, key: o.newKey, keyPrimary: false, reveal: true,
				tx:    o.reveal(t, o.old, o.oldSignature(t, o.old), o.newKey),
				flags: [][2]bool{{false, false}, {true, false}},
				ready: func(t *testing.T) { o.bind(t, o.old.pub, o.newKey.addr, common.RecoveryBindDelayBlocks) }}
		},
		"vouched": func(t *testing.T) boundShape {
			owner := registeredStageBKey(t)
			fund(owner.addr)
			key := secondaryKey(t)
			return boundShape{owner: owner.addr, key: key, keyPrimary: false,
				tx: vouch(t, owner, key, false), flags: [][2]bool{{false, false}}}
		},
	}
}

// The design's rule, shape by shape: a key whose record names another
// identity - in force, or voided by a break - is refused in verify; a reveal
// into it can never apply (the reveal lane and the pool drop it); and should
// a block ever bring it to application, the block fails instead of moving the
// key (no takeover).
func TestBoundKeyIsRefusedInEveryShape(t *testing.T) {
	logger.InitLogger()
	other := testAddress(0x66)
	for name, build := range boundShapes() {
		for _, voided := range []bool{false, true} {
			name, build, voided := name, build, voided
			t.Run(fmt.Sprintf("%s/voided=%v", name, voided), func(t *testing.T) {
				s := build(t)
				if s.ready != nil {
					s.ready(t)
				}
				for _, f := range s.flags {
					if !verifyWith(s.tx, f[0], f[1]) {
						t.Fatalf("%s: setup: the registration does not verify with the key unbound (pause flags %v)", name, f)
					}
				}
				// The key is bound elsewhere first (a forged vouch, at height 50).
				if err := registerPubKey(enclosed(t, s.key, other, s.keyPrimary), 50, 1); err != nil {
					t.Fatal(err)
				}
				if voided {
					if err := pubkeys.RecordSchemeBreak(55, pubkeys.BothSlots); err != nil {
						t.Fatal(err)
					}
					if !pubkeys.VoidedAsOf(s.key.addr.GetBytes(), 60) {
						t.Fatalf("%s: setup: the binding was not voided", name)
					}
				}
				for _, f := range s.flags {
					if verifyWith(s.tx, f[0], f[1]) {
						t.Fatalf("%s (voided %v): a key bound to another identity was registered (pause flags %v)", name, voided, f)
					}
				}
				if s.reveal {
					if _, err := transactionsDefinition.RevealBindHeight(s.tx, pubkeys.NoHeightLimit); !transactionsDefinition.RevealCanNeverApply(err) {
						t.Fatalf("%s (voided %v): a reveal into a key bound elsewhere is not one that can never apply: %v", name, voided, err)
					}
				}
				for _, voucher := range []byte{pubkeys.NotVoidable, pubkeys.Slot1, pubkeys.Slot2} {
					if err := registerPubKey(enclosed(t, s.key, s.owner, s.keyPrimary), 60, voucher); err == nil {
						t.Fatalf("%s (voided %v): applying a registration of a key bound elsewhere did not fail (voucher slot %d)", name, voided, voucher)
					}
				}
				rec, err := pubkeys.LoadPubKey(s.key.addr.GetBytes())
				if err != nil || !bytes.Equal(rec.MainAddress.GetBytes(), other.GetBytes()) {
					t.Fatalf("%s (voided %v): the key moved: %v", name, voided, err)
				}
				if pubkeys.IsRegisteredUnder(s.owner, s.key.addr) {
					t.Fatalf("%s (voided %v): the key entered the owner's list", name, voided)
				}
				requireKeyListsNameTheirOwner(t)
			})
		}
	}
}

// Recon B8 ("laundering voidability"): a forger of the live primary vouches
// its own key X into victim V (a forged V signature, voidable), then opens
// its own address - IdentityAddress(X, Y) - with X. That opening is no
// longer a takeover that makes X non-voidable while it stays in V's list:
// X is bound to V and opens nothing else, before and after a break voids it.
func TestForgedVouchThenOpeningCannotLaunder(t *testing.T) {
	logger.InitLogger()
	victim := registeredStageBKey(t)
	fund(victim.addr)
	forger := pairIdentity(t)
	fund(forger.id)

	forged := vouch(t, victim, forger.k1, true)
	if !verifyNow(forged) {
		t.Fatal("setup: the forged vouch does not verify")
	}
	applyRegistration(t, forged, 100)
	if len(pubkeys.RegistrationRecord(forger.k1.addr)) != 9 {
		t.Fatal("setup: the vouched key is not voidable")
	}

	launder := forger.opening(t, forger.k1, true, forger.k2.addr, nil, 1)
	for _, f := range [][2]bool{{false, false}, {true, false}} {
		if verifyWith(launder, f[0], f[1]) {
			t.Fatalf("the forger opened its own address with the key it vouched into the victim (pause flags %v)", f)
		}
	}
	if err := registerPubKey(launder.TxData.Pubkey, 101, 0); err == nil {
		t.Fatal("applying the laundering opening did not fail")
	}
	rec, _ := pubkeys.LoadPubKey(forger.k1.addr.GetBytes())
	if !bytes.Equal(rec.MainAddress.GetBytes(), victim.addr.GetBytes()) || len(pubkeys.RegistrationRecord(forger.k1.addr)) != 9 {
		t.Fatal("the vouched key lost its binding to the victim or its voidability")
	}

	pausePrimaryAt(t, 102)
	if !pubkeys.VoidedAsOf(forger.k1.addr.GetBytes(), 102) {
		t.Fatal("the break did not void the forged key")
	}
	if verifyWith(launder, true, false) {
		t.Fatal("after the break the forger opened its address with the voided key")
	}
	// The forger's other key, bound to nothing, still opens the forger's own address.
	if !verifyWith(forger.opening(t, forger.k2, false, forger.k1.addr, nil, 2), true, false) {
		t.Fatal("the forger's unbound key could not open its own address")
	}
	requireKeyListsNameTheirOwner(t)
}

// A key of the sender that a break voided registers again for the sender -
// here by a vouched registration signed with the live spare - and nobody else
// can take it while it is voided. A rewind of the second registration leaves
// it voided again, with its first record.
func TestVoidedKeyRegistersAgainForItsIdentity(t *testing.T) {
	logger.InitLogger()
	victim := registeredStageBKey(t)
	fund(victim.addr)
	key := plantedSpare(t, victim)
	pausePrimaryAt(t, 101)
	if !pubkeys.VoidedAsOf(key.addr.GetBytes(), 101) {
		t.Fatal("setup: the planted key was not voided")
	}

	thief := anotherRegisteredKey(t)
	fund(thief.addr)
	if verifyWith(vouchedBy(t, thief.addr, key, false, *thief.spare, false), primaryPaused, secondaryLive) {
		t.Fatal("another identity took a voided key")
	}

	again := vouchedBy(t, victim.addr, key, false, *victim.spare, false)
	if !verifyWith(again, primaryPaused, secondaryLive) {
		t.Fatal("the identity cannot register its voided key again")
	}
	applyRegistration(t, again, 200)
	if !pubkeys.RegisteredAsOf(key.addr.GetBytes(), 200) || pubkeys.RegistrationHeight(key.addr.GetBytes()) != 200 {
		t.Fatal("the voided key registered again is not in force from its new height")
	}
	rec, _ := pubkeys.LoadPubKey(key.addr.GetBytes())
	if !bytes.Equal(rec.MainAddress.GetBytes(), victim.addr.GetBytes()) {
		t.Fatal("the key's record no longer names its identity")
	}
	requireKeyListsNameTheirOwner(t)

	UnregisterPubKeysAtHeight(200)
	if !pubkeys.VoidedAsOf(key.addr.GetBytes(), 300) || pubkeys.RegistrationHeight(key.addr.GetBytes()) != 100 {
		t.Fatal("rewinding the second registration did not restore the voided record")
	}
	if !pubkeys.IsRegisteredUnder(victim.addr, key.addr) {
		t.Fatal("rewinding the second registration removed the key from its identity's list")
	}
	requireKeyListsNameTheirOwner(t)
}

// registerPubKey's "already held" test reads the key record as well as the
// list: a list entry whose record names another identity is not the
// identity's key, and registering it is an error, not a silent rewrite of the
// record (recon B7, the stale-entry rebinding).
func TestHeldKeyMustNameItsIdentity(t *testing.T) {
	logger.InitLogger()
	owner := registeredStageBKey(t)
	key := secondaryKey(t)
	if err := registerPubKey(enclosed(t, key, owner.addr, false), 50, 0); err != nil {
		t.Fatal(err)
	}
	// A record that names another identity while the key sits in owner's list
	// (what a takeover used to leave behind).
	if err := StorePubKey(enclosed(t, key, testAddress(0x67), false)); err != nil {
		t.Fatal(err)
	}
	if err := registerPubKey(enclosed(t, key, owner.addr, false), 60, 0); err == nil {
		t.Fatal("a list entry whose record names another identity was re-registered")
	}
	rec, _ := pubkeys.LoadPubKey(key.addr.GetBytes())
	if rec.MainAddress.ByteValue != testAddress(0x67).ByteValue {
		t.Fatal("the record was rewritten")
	}
}

// A rewind of a registration still restores the registry: the record, the
// list entry and the registration record go, and the key - unbound again -
// may then be registered by another identity.
func TestRewindOfARegistrationRestoresTheRegistry(t *testing.T) {
	logger.InitLogger()
	owner := registeredStageBKey(t)
	fund(owner.addr)
	other := anotherRegisteredKey(t)
	fund(other.addr)
	key := secondaryKey(t)

	reg := vouch(t, owner, key, false)
	if !verifyNow(reg) {
		t.Fatal("setup: the registration does not verify")
	}
	applyRegistration(t, reg, 60)
	if verifyNow(vouch(t, other, key, false)) {
		t.Fatal("another identity took a registered key")
	}
	requireKeyListsNameTheirOwner(t)

	UnregisterPubKeysAtHeight(60)
	if _, err := pubkeys.LoadPubKey(key.addr.GetBytes()); err == nil {
		t.Fatal("the rewound registration left its key record")
	}
	if pubkeys.IsRegisteredUnder(owner.addr, key.addr) || len(pubkeys.RegistrationRecord(key.addr)) != 0 {
		t.Fatal("the rewound registration left its list entry or registration record")
	}
	if !verifyNow(vouch(t, other, key, false)) {
		t.Fatal("after the rewind the unbound key cannot be registered by another identity")
	}
	requireKeyListsNameTheirOwner(t)
}

// The invariant across a mixed history: openings, vouched registrations, a
// break, a revival, refused takeovers, and rewinds.
func TestKeyListsNameTheirOwner(t *testing.T) {
	logger.InitLogger()
	victim := registeredStageBKey(t)
	fund(victim.addr)
	o := pairIdentity(t)
	fund(o.id)

	open := o.opening(t, o.k1, true, o.k2.addr, nil, 1)
	if !verifyNow(open) {
		t.Fatal("setup: the opening does not verify")
	}
	applyRegistration(t, open, 90)
	planted := plantedSpare(t, victim) // height 100
	// The opened identity tries to take the planted key and the victim's own.
	for _, k := range []stageBKey{planted, *victim.spare} {
		if err := registerPubKey(enclosed(t, k, o.id, false), 100, 0); err == nil {
			t.Fatal("a key bound to the victim moved")
		}
	}
	pausePrimaryAt(t, 101)
	again := vouchedBy(t, victim.addr, planted, false, *victim.spare, false)
	if !verifyWith(again, primaryPaused, secondaryLive) {
		t.Fatal("setup: the voided key cannot be registered again")
	}
	applyRegistration(t, again, 120)
	requireKeyListsNameTheirOwner(t)
	UnregisterPubKeysAboveHeight(95, 120)
	requireKeyListsNameTheirOwner(t)
	UnregisterPubKeysAboveHeight(0, 95)
	requireKeyListsNameTheirOwner(t)
}
