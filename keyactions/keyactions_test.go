package keyactions

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/testhome"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

func TestMain(m *testing.M) { os.Exit(testhome.Run(m)) }

func identityWallet(t *testing.T, phrase bool) *wallet.Wallet {
	t.Helper()
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("keyactions-test-password")
	if phrase {
		p, err := wallet.NewMnemonic24()
		if err != nil {
			t.Fatal(err)
		}
		if err := w.SetMnemonic(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.GenerateIdentityAccounts(); err != nil {
		t.Fatalf("cannot build wallet: %v", err)
	}
	return &w
}

func registered(ids ...wallet.RegisteredKey) wallet.RegisteredKeys {
	k := wallet.RegisteredKeys{Keys: ids}
	for _, r := range ids {
		if r.Primary {
			k.AnyPrimary, k.HasPrimary = true, true
		} else {
			k.AnySecondary, k.HasSecondary = true, true
		}
	}
	return k
}

func key(acc wallet.Account, primary bool) wallet.RegisteredKey {
	return wallet.RegisteredKey{Address: acc.Address.ByteValue, Primary: primary}
}

func partnerOf(t *testing.T, opt []byte) common.Address {
	t.Helper()
	var p common.Address
	if err := p.Init(opt[:common.AddressLength]); err != nil {
		t.Fatal(err)
	}
	return p
}

// The opening is built with the live slot's identity key and the partner id,
// whatever is paused; C only when the SIGNING slot is live, the wallet has a
// phrase and the account has no escrow/multisig policy. The table covers
// signing slot paused/live x phrase/no phrase x policy.
func TestOpeningUsesTheLiveSlotsKeyAndThePartner(t *testing.T) {
	common.SetChainTagForTest(t, [32]byte{0x7E, 0x57})
	withRec, partnerOnly := 2*common.AddressLength, common.AddressLength
	for _, c := range []struct {
		name                           string
		primaryPaused, secondaryPaused bool
		bound                          int // wallet key (1 or 2) the node reports bound elsewhere, 0 none
		phrase, policy                 bool
		wantPrimary                    bool
		wantOpt                        int
	}{
		{"primary live, phrase", false, true, 0, true, false, true, withRec},
		{"primary live, no phrase", false, true, 0, false, false, true, partnerOnly},
		{"primary paused, phrase", true, false, 0, true, false, false, withRec},
		{"primary paused, no phrase", true, false, 0, false, false, false, partnerOnly},
		{"both live, phrase", false, false, 0, true, false, true, withRec},
		// Signed by a PAUSED slot (the live key is bound elsewhere): the
		// partner only, even with a phrase.
		{"paused secondary signs, phrase", false, true, 1, true, false, false, partnerOnly},
		{"paused primary signs, phrase", true, false, 2, true, false, true, partnerOnly},
		{"paused secondary signs, no phrase", false, true, 1, false, false, false, partnerOnly},
		// A policy account opens with the partner only.
		{"policy account, phrase", false, true, 0, true, true, true, partnerOnly},
		{"policy account, primary paused, phrase", true, false, 0, true, true, false, partnerOnly},
	} {
		w := identityWallet(t, c.phrase)
		keys := wallet.RegisteredKeys{}
		switch c.bound {
		case 1:
			keys.BoundElsewhere = [][common.AddressLength]byte{w.Account1.Address.ByteValue}
		case 2:
			keys.BoundElsewhere = [][common.AddressLength]byte{w.Account2.Address.ByteValue}
		}
		a, err := AccountOpening(w, keys, c.policy, c.primaryPaused, c.secondaryPaused)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if a.Kind != Opening || a.SignPrimary != c.wantPrimary || a.Key.Primary != c.wantPrimary {
			t.Fatalf("%s: kind %s, signs primary %v, key primary %v", c.name, a.Kind, a.SignPrimary, a.Key.Primary)
		}
		if !bytes.Equal(a.Recipient.GetBytes(), common.RecoveryCommitAddress.GetBytes()) || len(a.OptData) != c.wantOpt {
			t.Fatalf("%s: recipient %s, OptData %d bytes, want %d", c.name, a.Recipient.GetHex(), len(a.OptData), c.wantOpt)
		}
		if !common.ProvesIdentity(w.MainAddress, a.Key.Address, partnerOf(t, a.OptData)) {
			t.Fatalf("%s: key and partner do not make the wallet's address", c.name)
		}
		tx, err := Build(w, a, keys, 7, account.Account{Address: w.MainAddress.ByteValue}.ReplyBytes())
		if err != nil {
			t.Fatalf("%s: build: %v", c.name, err)
		}
		if a.PartnerProof != (c.bound != 0) || (len(tx.TxData.OptData) > 2*common.AddressLength) != a.PartnerProof {
			t.Fatalf("%s: wrong partner proof in built transaction", c.name)
		}
		if !tx.IsCommitmentRegistration() || tx.TxData.Amount != 0 || tx.Height != 7 {
			t.Fatalf("%s: built transaction is no opening", c.name)
		}
	}
}

func TestPolicyAccountReadsTheNodesRecord(t *testing.T) {
	w := identityWallet(t, false)
	for _, c := range []struct {
		acc  account.Account
		want bool
	}{
		{account.Account{Address: w.MainAddress.ByteValue}, false},
		{account.Account{Address: w.MainAddress.ByteValue, TransactionDelay: 10}, true},
		{account.Account{Address: w.MainAddress.ByteValue, MultiSignNumber: 2}, true},
		{account.Account{Address: [common.AddressLength]byte{1}, TransactionDelay: 10}, false},
	} {
		if got, err := PolicyAccount(c.acc.ReplyBytes(), w.MainAddress); err != nil || got != c.want {
			t.Fatalf("account %+v: policy %v, want %v", c.acc, got, c.want)
		}
	}
	if _, err := PolicyAccount([]byte("Timeout"), w.MainAddress); err == nil {
		t.Fatal("no record read as a policy account")
	}
}

// An identity opened with the partner only and a phrase wallet: "Set
// recovery commitment" builds the commitment change with C, enclosing the
// registered live key and keeping the spare in force; from a policy account
// it pays the hold.
func TestSetRecoveryCommitment(t *testing.T) {
	common.SetChainTagForTest(t, [32]byte{0x7E, 0x57})
	w := identityWallet(t, true)
	keys := registered(key(w.Account1, true))
	keys.SpareCommit = w.Account2.Address
	if !NeedsRecoveryCommitment(w, keys) {
		t.Fatal("a P-only opened account of a phrase wallet needs its recovery commitment")
	}
	a, err := SetRecoveryCommitment(w, keys, false, true)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := w.RecoveryCommitmentAddress(0)
	if a.Kind != RecoveryCommitment || !a.SignPrimary || len(a.OptData) != 2*common.AddressLength ||
		partnerOf(t, a.OptData).ByteValue != w.Account2.Address.ByteValue ||
		!bytes.Equal(a.OptData[common.AddressLength:], want.GetBytes()) {
		t.Fatalf("kind %s, OptData %x", a.Kind, a.OptData)
	}
	acc := account.Account{Address: w.MainAddress.ByteValue, TransactionDelay: common.MaxTransactionDelay}
	tx, err := Build(w, a, keys, 1, acc.ReplyBytes())
	if err != nil {
		t.Fatal(err)
	}
	if !tx.IsCommitmentRegistration() || !transactionsDefinition.PaysHoldFee(tx, common.HeldTxFeePerWeek) {
		t.Fatal("the commitment change from an escrow account must pay its hold")
	}
	// The registered key's scheme paused: no commitment can be set.
	if _, err := SetRecoveryCommitment(w, keys, true, false); err == nil {
		t.Fatal("a paused scheme's key set a commitment")
	}
	// Already has one, or no phrase, or unopened: nothing to set.
	has := keys
	has.RecoveryPending = want
	if NeedsRecoveryCommitment(w, has) {
		t.Fatal("a pending commitment still asks for one")
	}
	if _, err := SetRecoveryCommitment(identityWallet(t, false), keys, false, true); err == nil {
		t.Fatal("a wallet without a phrase set a commitment")
	}
	if _, err := SetRecoveryCommitment(w, wallet.RegisteredKeys{}, false, true); err == nil {
		t.Fatal("an unopened account set a commitment")
	}
	// Final fix wave C5: a pending spare (which another's signature may have
	// set) is not re-affirmed under the owner's signature: the spare in force
	// is named first.
	pending := keys
	pending.SparePending.ByteValue[0] = 0x99
	a, err = SetRecoveryCommitment(w, pending, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if partnerOf(t, a.OptData).ByteValue != w.Account2.Address.ByteValue {
		t.Fatal("the commitment named the pending spare, not the spare in force")
	}
}

// A key reported bound to another identity (squatted) is skipped: the owner
// opens with its other identity key.
func TestOpeningSkipsAKeyBoundElsewhere(t *testing.T) {
	w := identityWallet(t, false)
	keys := wallet.RegisteredKeys{BoundElsewhere: [][common.AddressLength]byte{w.Account1.Address.ByteValue}}
	a, err := AccountOpening(w, keys, false, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if a.Key.Primary || !bytes.Equal(a.Key.GetBytes(), w.Account2.PublicKey.GetBytes()) {
		t.Fatal("the opening did not take the other identity key")
	}
	if len(a.OptData) != common.AddressLength {
		t.Fatal("an opening by a paused scheme's key must carry the partner only")
	}
}

// A commitment change encloses a key registered to the sender, of a live
// scheme, and names the other slot's key as the spare.
func TestCommitmentChangeEnclosesTheRegisteredLiveKey(t *testing.T) {
	w := identityWallet(t, false)
	keys := registered(key(w.Account1, true))
	a, err := AccountOpening(w, keys, false, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if a.Kind != CommitmentChange || !a.SignPrimary || !bytes.Equal(a.Key.GetBytes(), w.Account1.PublicKey.GetBytes()) {
		t.Fatalf("kind %s, signs primary %v", a.Kind, a.SignPrimary)
	}
	if partnerOf(t, a.OptData).ByteValue != w.Account2.Address.ByteValue {
		t.Fatal("the spare must be the wallet's secondary key")
	}
	if _, err := AccountOpening(w, keys, false, true, false); err == nil {
		t.Fatal("a commitment change by a paused scheme's key was built")
	}
	var c common.Address
	c.ByteValue[0] = 1
	if _, err := AccountOpening(w, wallet.RegisteredKeys{SparePending: c}, false, false, true); err == nil {
		t.Fatal("an opening was built for an identity with a commitment")
	}
}

// "Register key" on an opened account sends the vouched registration: signed
// by the registered key of the other, live slot, with a proof of possession
// that verifies, to the key-register address.
func TestRegisterKeySendsAVouchedRegistration(t *testing.T) {
	common.SetChainTagForTest(t, [32]byte{0x7E, 0x57})
	w := identityWallet(t, false)
	keys := registered(key(w.Account1, true))
	// Not the committed spare (none in force, or another key committed):
	// the registered live primary vouches.
	keys.SparePending = w.Account2.Address
	a, err := RegisterKey(w, keys, false, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if a.Kind != Vouched || !a.SignPrimary || a.Key.Primary ||
		!bytes.Equal(a.Recipient.GetBytes(), common.KeyRegisterAddress.GetBytes()) {
		t.Fatalf("kind %s, signs primary %v, recipient %s", a.Kind, a.SignPrimary, a.Recipient.GetHex())
	}
	tx, err := Build(w, a, keys, 3, account.Account{Address: w.MainAddress.ByteValue}.ReplyBytes())
	if err != nil {
		t.Fatal(err)
	}
	if !tx.IsVouchedRegistration() || !bytes.Equal(tx.TxData.Recipient.GetBytes(), common.KeyRegisterAddress.GetBytes()) {
		t.Fatal("the built transaction is no vouched registration")
	}
	if err := tx.KeyPossessionRefusal(common.SigName(), common.SigName2()); err != nil {
		t.Fatalf("the proof of possession does not verify: %v", err)
	}
	if err := tx.SignTx(w, a.SignPrimary); err != nil {
		t.Fatal(err)
	}
	if tx.SignatureSlot() != 1 {
		t.Fatal("the vouched registration must be signed by the primary (voucher) key")
	}
}

// The committed spare in force always registers itself (pure registration to
// the sender, signed by the key it carries: never voidable) - whether the
// voucher's scheme is live or paused.
func TestRegisterKeyAlwaysSendsTheCommittedSparesOwnRegistration(t *testing.T) {
	w := identityWallet(t, false)
	keys := registered(key(w.Account1, true))
	keys.SpareCommit = w.Account2.Address
	for _, pauses := range [][2]bool{{false, true}, {true, false}, {false, false}} {
		a, err := RegisterKey(w, keys, false, pauses[0], pauses[1])
		if err != nil {
			t.Fatal(err)
		}
		if a.Kind != CommittedSpare || a.SignPrimary || a.Key.Primary || a.Recipient != w.MainAddress {
			t.Fatalf("pauses %v: kind %s, signs primary %v", pauses, a.Kind, a.SignPrimary)
		}
		tx, err := Build(w, a, keys, 3, account.Account{Address: w.MainAddress.ByteValue}.ReplyBytes())
		if err != nil {
			t.Fatal(err)
		}
		if !tx.IsPureRegistration() || tx.IsVouchedRegistration() || len(tx.TxData.OptData) != 0 {
			t.Fatalf("pauses %v: the committed spare's registration must be a pure registration", pauses)
		}
	}
	// Not the committed spare: no way while the voucher is paused.
	keys.SpareCommit = common.Address{}
	keys.SparePending = w.Account2.Address
	if _, err := RegisterKey(w, keys, false, true, false); err == nil || !strings.Contains(err.Error(), "paused") {
		t.Fatalf("expected a paused-voucher refusal, got %v", err)
	}
}

// After a voted replacement of the primary scheme the wallet holds a new,
// unregistered primary key: the registered secondary vouches for it.
func TestRegisterKeyAfterAPrimaryReplacement(t *testing.T) {
	w := identityWallet(t, false)
	var oldPrimary [common.AddressLength]byte
	oldPrimary[0] = 0x0F
	keys := registered(wallet.RegisteredKey{Address: oldPrimary, Primary: true}, key(w.Account2, false))
	a, err := RegisterKey(w, keys, false, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if a.Kind != Vouched || a.SignPrimary || !a.Key.Primary {
		t.Fatalf("kind %s, signs primary %v, key primary %v", a.Kind, a.SignPrimary, a.Key.Primary)
	}
	if !bytes.Equal(a.Key.MainAddress.GetBytes(), w.MainAddress.GetBytes()) {
		t.Fatal("the key must name the wallet's identity")
	}
}

func TestRegisterKeyRefusals(t *testing.T) {
	w := identityWallet(t, false)
	both := registered(key(w.Account1, true), key(w.Account2, false))
	if _, err := RegisterKey(w, both, false, false, true); err == nil || !strings.Contains(err.Error(), "both keys") {
		t.Fatalf("both registered: %v", err)
	}
	bound := registered(key(w.Account1, true))
	bound.BoundElsewhere = [][common.AddressLength]byte{w.Account2.Address.ByteValue}
	if _, err := RegisterKey(w, bound, false, false, true); err == nil || !strings.Contains(err.Error(), "bound to another identity") {
		t.Fatalf("bound elsewhere: %v", err)
	}
	// An unopened account: "Register key" opens it.
	a, err := RegisterKey(w, wallet.RegisteredKeys{}, false, false, true)
	if err != nil || a.Kind != Opening {
		t.Fatalf("unopened: kind %s err %v", a.Kind, err)
	}
}

// From an escrow account: an opening is never held (no hold fee), nor is the
// committed spare's own registration; a commitment change of a key holder
// pays its hold.
func TestBuildChargesTheHoldOnlyWhereTheNodeHolds(t *testing.T) {
	w := identityWallet(t, false)
	acc := account.Account{Address: w.MainAddress.ByteValue, TransactionDelay: common.MaxTransactionDelay}
	open, err := AccountOpening(w, wallet.RegisteredKeys{}, true, false, true)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := Build(w, open, wallet.RegisteredKeys{}, 1, acc.ReplyBytes())
	if err != nil {
		t.Fatal(err)
	}
	if transactionsDefinition.PaysHoldFee(tx, common.HeldTxFeePerWeek) {
		t.Fatal("an opening paid a hold fee")
	}
	keys := registered(key(w.Account1, true))
	change, err := AccountOpening(w, keys, false, false, true)
	if err != nil {
		t.Fatal(err)
	}
	tx, err = Build(w, change, keys, 1, acc.ReplyBytes())
	if err != nil {
		t.Fatal(err)
	}
	if !transactionsDefinition.PaysHoldFee(tx, common.HeldTxFeePerWeek) {
		t.Fatal("a commitment change from an escrow account did not pay its hold")
	}
	// The committed spare's own registration is never held (final fix wave
	// N3): from an escrow account, as from a multisig one, no hold fee.
	spareKeys := registered(key(w.Account1, true))
	spareKeys.SpareCommit = w.Account2.Address
	multisig := account.Account{Address: w.MainAddress.ByteValue, MultiSignNumber: 1,
		MultiSignAddresses: [][common.AddressLength]byte{{9}}}
	for name, policy := range map[string]account.Account{"escrow": acc, "multisig": multisig} {
		spare, err := RegisterKey(w, spareKeys, true, true, false)
		if err != nil || spare.Kind != CommittedSpare {
			t.Fatalf("%s: kind %s err %v", name, spare.Kind, err)
		}
		tx, err = Build(w, spare, spareKeys, 1, policy.ReplyBytes())
		if err != nil {
			t.Fatal(err)
		}
		if transactionsDefinition.PaysHoldFee(tx, common.HeldTxFeePerWeek) {
			t.Fatalf("%s: the committed spare's registration paid a hold fee", name)
		}
	}
}

func TestPUBARequestNamesBothKeys(t *testing.T) {
	w := identityWallet(t, false)
	want := append(append(append([]byte("PUBA"), w.MainAddress.GetBytes()...), w.Account1.Address.GetBytes()...),
		w.Account2.Address.GetBytes()...)
	if !bytes.Equal(PUBARequest(w), want) {
		t.Fatal("PUBA request must name the identity and both of the wallet's keys")
	}
}

// Stage 2A (GENESIS-02), carried from the web UI: a phrase wallet whose
// recovery commitment cannot be derived (no ChainTag) gets no opening at all.
func TestOpeningOfAPhraseWalletNeedsTheChainTag(t *testing.T) {
	w := identityWallet(t, true)
	common.ClearChainTagForTest(t)
	if _, err := AccountOpening(w, wallet.RegisteredKeys{}, false, false, true); !errors.Is(err, common.ErrChainTagUnset) {
		t.Fatalf("opening built without the tag: %v", err)
	}
}

// Stage 2C task 1, I-2: after a primary replacement, an unopened wallet's
// only in-force identity key is its secondary. Opened with it while the
// secondary slot is paused, the account would hold only a paused-slot key
// and a spare of a retired scheme that can never register - frozen. The
// opening is refused, naming the address reveal; with the primary paused
// the secondary is live and opens as usual.
func TestOpeningRefusedWhenItWouldLeaveOnlyAPausedSlotKey(t *testing.T) {
	w := identityWallet(t, false)
	w.Account1 = identityWallet(t, false).Account1 // a new primary key: the old scheme was replaced
	if _, err := AccountOpening(w, wallet.RegisteredKeys{}, false, false, true); err == nil ||
		!strings.Contains(err.Error(), "address reveal") {
		t.Fatalf("an opening leaving only a paused-slot key was not refused with a pointer to the address reveal: %v", err)
	}
	a, err := AccountOpening(w, wallet.RegisteredKeys{}, false, true, false)
	if err != nil {
		t.Fatalf("with the secondary live the opening was refused: %v", err)
	}
	if a.Key.Primary || !bytes.Equal(a.Key.GetBytes(), w.Account2.PublicKey.GetBytes()) {
		t.Fatal("the opening did not take the live secondary identity key")
	}
}

// GHSA-cx8j-22c5-582f: an escrow or multisig account that holds another key of
// the scheme cannot replace it, and the wallet says so before sending; the
// first key of the scheme, and any key of an ordinary account, are vouched for.
func TestRegisterKeyOfAPolicyAccountReplacesNoKey(t *testing.T) {
	w, other := identityWallet(t, false), identityWallet(t, false)
	first := registered(key(w.Account1, true))
	held := key(other.Account2, false)
	held.Scheme = common.SigName2()
	replaced := registered(key(w.Account1, true), held)
	for name, c := range map[string]struct {
		keys            wallet.RegisteredKeys
		policy, refused bool
	}{
		"policy, another key held": {replaced, true, true},
		"policy, first key":        {first, true, false},
		"plain, another key held":  {replaced, false, false},
	} {
		a, err := RegisterKey(w, c.keys, c.policy, false, true)
		if c.refused != (err != nil) || (err != nil && !strings.Contains(err.Error(), "recovery phrase")) || (err == nil && a.Kind != Vouched) {
			t.Errorf("%s: kind %q, %v", name, a.Kind, err)
		}
	}
}
