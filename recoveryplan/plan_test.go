package recoveryplan

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

func TestPlanRecoversTheUnregisteredSlotWithTheCurrentSecret(t *testing.T) {
	w := wallet.NewTestRecoveryWallet(bytes.Repeat([]byte{7}, 64), bytes.Repeat([]byte{3}, common.PubKeyLength()))
	checkCommitmentPlan(t, w)
}

func TestPlanRecoversFromWebWalletFile(t *testing.T) {
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("file-recovery-test")
	defer w.Wipe()
	if err := w.GenerateIdentityAccounts(); err != nil {
		t.Fatal(err)
	}
	if err := w.EnableFileRecovery(); err != nil {
		t.Fatal(err)
	}
	checkCommitmentPlan(t, &w)
}

func checkCommitmentPlan(t *testing.T, w *wallet.Wallet) {
	t.Helper()
	c2, _ := w.RecoveryCommitmentAddress(2)
	c3, _ := w.RecoveryCommitmentAddress(3)
	p, err := Make(w, wallet.RegisteredKeys{HasPrimary: false, HasSecondary: true, RecoveryCommit: c2}, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !p.SlotPrimary || p.Next != c3 {
		t.Fatalf("wrong slot or next commitment: %+v", p)
	}
	s2, _ := w.RecoverySecret(2)
	if !bytes.Equal(p.Secret, s2) {
		t.Fatal("not the secret that opens the current commitment")
	}
	id, tag, payload, err := transactionsDefinition.ParseRecoveryBind(p.BindData)
	if err != nil || id != w.MainAddress {
		t.Fatalf("bind data names %v (%v)", id, err)
	}
	wantTag, _ := common.RecoveryTag(s2)
	wantPayload, _ := common.RecoveryPayload(w.MainAddress, p.NewKey.Address, c3, s2)
	if tag != wantTag || payload != wantPayload {
		t.Fatal("bind data does not commit to this reveal")
	}
	if p.BindKey != common.RecoveryBindKey(w.MainAddress, wantTag, wantPayload) {
		t.Fatal("the plan names the wrong bind key")
	}
	if !bytes.Equal(p.RevealOptData(), transactionsDefinition.BuildRecoveryRevealOptData(s2, c3)) {
		t.Fatal("the reveal data does not open this plan's commitment")
	}
}

func TestPlanRefusesWhenNothingToRecover(t *testing.T) {
	w := wallet.NewTestRecoveryWallet(bytes.Repeat([]byte{7}, 64), bytes.Repeat([]byte{3}, common.PubKeyLength()))
	c0, _ := w.RecoveryCommitmentAddress(0)
	if _, err := Make(w, wallet.RegisteredKeys{HasPrimary: true, HasSecondary: true, RecoveryCommit: c0}, false, nil); err == nil {
		t.Fatal("planned a recovery with both current keys registered")
	}
	if _, err := Make(w, wallet.RegisteredKeys{}, false, nil); err == nil {
		t.Fatal("planned a recovery without a commitment")
	}
}

// An account whose registered key belongs to the live scheme needs no
// recovery, even though its spare is not registered: the spare stays
// unpublished on purpose, behind its committed address.
func TestNothingToRecoverWithALiveRegisteredKey(t *testing.T) {
	w := wallet.NewTestRecoveryWallet(bytes.Repeat([]byte{7}, 64), bytes.Repeat([]byte{3}, common.PubKeyLength()))
	c0, _ := w.RecoveryCommitmentAddress(0)
	var spare common.Address
	spare.ByteValue[0] = 9
	keys := wallet.RegisteredKeys{HasPrimary: true, AnyPrimary: true, RecoveryCommit: c0, SpareCommit: spare}
	if _, err := Make(w, keys, false, nil); err == nil {
		t.Fatal("a recovery was planned for an account whose live-scheme key works")
	}
	// The same account once its primary scheme is paused does need one.
	if _, err := Make(w, keys, true, nil); err != nil && err.Error() == errNothingToRecover.Error() {
		t.Fatal("no recovery offered although the only registered key is paused")
	}
}

// Stage 2A: without the ChainTag no recovery secret derives, and a plan says
// so - an address opening in particular must not go ahead without C_0.
func TestPlanRefusedWithoutTag(t *testing.T) {
	w := wallet.NewTestRecoveryWallet(bytes.Repeat([]byte{7}, 64), bytes.Repeat([]byte{3}, common.PubKeyLength()))
	c0, _ := w.RecoveryCommitmentAddress(0)
	common.ClearChainTagForTest(t)
	if _, err := Make(w, wallet.RegisteredKeys{HasSecondary: true, RecoveryCommit: c0}, false, nil); !errors.Is(err, common.ErrChainTagUnset) {
		t.Fatalf("commitment recovery without the tag: %v", err)
	}
	// Any two key ids: the plan stops at C_0 before it uses them.
	w.IdentityKeys = [2]common.Address{{ByteValue: [common.AddressLength]byte{1}}, {ByteValue: [common.AddressLength]byte{2}}}
	if _, err := Make(w, wallet.RegisteredKeys{}, false, nil); !errors.Is(err, common.ErrChainTagUnset) {
		t.Fatalf("address opening without the tag: %v", err)
	}
}

// identityWallet is a wallet restored from a fresh phrase: two keys, its
// address the identity of their ids (stage 2B design section 1).
func identityWallet(t *testing.T) *wallet.Wallet {
	t.Helper()
	w := wallet.EmptyWallet(1, common.SigName(), common.SigName2())
	w.HomePath = t.TempDir()
	w.SetPassword("plan-test-password")
	w.Iv = wallet.GenerateNewIv()
	phrase, err := wallet.NewMnemonic24()
	if err != nil {
		t.Fatal(err)
	}
	if err := w.RestoreSecretKeyFromMnemonic(string(phrase), true); err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	return &w
}

// retiredSchemes stand for the two schemes a chain used and replaced, the
// ones a retiredIdentityWallet's address was made under.
var retiredSchemes = []string{"Falcon-512", "MAYO-1"}

// retiredIdentityWallet is a wallet whose address commits to two keys of
// retiredSchemes and whose current keys, from the same phrase, are of the
// schemes in force - a wallet that never opened its account before both its
// schemes were replaced, the case the address reveal exists for.
func retiredIdentityWallet(t *testing.T) *wallet.Wallet {
	t.Helper()
	w := wallet.EmptyWallet(1, retiredSchemes[0], retiredSchemes[1])
	w.HomePath = t.TempDir()
	w.SetPassword("plan-test-password")
	w.Iv = wallet.GenerateNewIv()
	phrase, err := wallet.NewMnemonic24()
	if err != nil {
		t.Fatal(err)
	}
	if err := w.RestoreSecretKeyFromMnemonic(string(phrase), true); err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	a1, err := wallet.GenerateNewAccountFromSeed(w, common.SigName(), true)
	if err != nil {
		t.Fatal(err)
	}
	a2, err := wallet.GenerateNewAccountFromSeed(w, common.SigName2(), false)
	if err != nil {
		t.Fatal(err)
	}
	w.Account1, w.Account2 = a1, a2
	w.SigName, w.SigName2 = common.SigName(), common.SigName2()
	return &w
}

// Stage 2B (design section 6): an address opening reveals one of the two keys
// the address commits to and names the other key's id, so that the pair makes
// the address - whichever slot's key the live scheme lets the wallet use.
func TestAddressOpeningPlanNamesThePartner(t *testing.T) {
	w := retiredIdentityWallet(t)
	for _, primaryPaused := range []bool{false, true} {
		p, err := Make(w, wallet.RegisteredKeys{}, primaryPaused, retiredSchemes)
		if err != nil {
			t.Fatal(err)
		}
		r, err := transactionsDefinition.ParseAddressReveal(p.RevealOptData())
		if err != nil {
			t.Fatal(err)
		}
		oldID, err := common.KeyID(r.OldScheme, r.OldPub)
		if err != nil {
			t.Fatal(err)
		}
		if !common.ProvesIdentity(w.MainAddress, oldID, r.Partner) {
			t.Fatalf("primary paused %v: the revealed key %s with partner %s does not make the address %s",
				primaryPaused, oldID.GetHex(), r.Partner.GetHex(), w.MainAddress.GetHex())
		}
		wantOld := w.IdentityKeys[0]
		if primaryPaused {
			wantOld = w.IdentityKeys[1]
		}
		if oldID.ByteValue != wantOld.ByteValue {
			t.Fatalf("primary paused %v: revealed key %s, want the live slot's identity key %s", primaryPaused, oldID.GetHex(), wantOld.GetHex())
		}
		if r.Spare.ByteValue != p.Spare.ByteValue || r.Next.ByteValue != p.Next.ByteValue || r.OldScheme != p.OldScheme {
			t.Fatal("the reveal data does not carry the plan")
		}
	}
}

// A wallet from before identity keys (migrated in a later step) has an
// address that is one key's hash, which no reveal can open any more: the plan
// says so instead of building a reveal consensus refuses.
func TestAddressOpeningPlanRefusesAWalletWithoutIdentityKeys(t *testing.T) {
	w := identityWallet(t)
	w.IdentityKeys = [2]common.Address{}
	w.MainAddress = w.Account1.Address
	if _, err := Make(w, wallet.RegisteredKeys{}, false, nil); err == nil || !strings.Contains(err.Error(), "identity keys") {
		t.Fatalf("a wallet without identity keys was planned an address opening: %v", err)
	}
}

// Stage 2B, KEYS-01: a reveal publishes its secret, and consensus refuses a
// reveal whose new key is bound to another identity - so the plan refuses
// first, from the node's PUBA answer, in both modes.
func TestPlanRefusesANewKeyBoundElsewhere(t *testing.T) {
	w := retiredIdentityWallet(t)
	c0, _ := w.RecoveryCommitmentAddress(0)
	recovery := wallet.RegisteredKeys{HasSecondary: true, AnySecondary: true, RecoveryCommit: c0}
	for name, keys := range map[string]wallet.RegisteredKeys{"address opening": {}, "recovery": recovery} {
		p, err := Make(w, keys, false, retiredSchemes)
		if err != nil {
			t.Fatalf("%s: setup: %v", name, err)
		}
		keys.BoundElsewhere = [][common.AddressLength]byte{p.NewKey.Address.ByteValue}
		if _, err := Make(w, keys, false, retiredSchemes); err == nil || !strings.Contains(err.Error(), "bound to another identity") {
			t.Fatalf("%s: a recovery into a key bound elsewhere was planned: %v", name, err)
		}
	}
}

// Final review C1: consensus refuses an address reveal with a key of a scheme
// in force - such an account opens with an opening registration. The plan
// says so instead of publishing the address key for a reveal that never
// applies, and names the other key when the first is bound elsewhere.
func TestAddressOpeningPlanRefusesAnAddressOfASchemeInForce(t *testing.T) {
	w := identityWallet(t)
	for _, primaryPaused := range []bool{false, true} {
		_, err := Make(w, wallet.RegisteredKeys{}, primaryPaused, nil)
		if err == nil || !strings.Contains(err.Error(), "opening registration") {
			t.Fatalf("primary paused %v: an address reveal was planned for an address of keys in force: %v", primaryPaused, err)
		}
	}
	keys := wallet.RegisteredKeys{BoundElsewhere: [][common.AddressLength]byte{w.Account1.Address.ByteValue}}
	_, err := Make(w, keys, false, nil)
	if err == nil || !strings.Contains(err.Error(), common.KeyIDText(w.Account2.Address.ByteValue)) {
		t.Fatalf("the plan did not name the other key to open with: %v", err)
	}
	keys.BoundElsewhere = append(keys.BoundElsewhere, w.Account2.Address.ByteValue)
	if _, err := Make(w, keys, false, nil); err == nil || !strings.Contains(err.Error(), "bound to another identity") {
		t.Fatalf("both keys bound elsewhere: %v", err)
	}
}

// Rule (b) of C1: an old address key bound to another identity cannot open
// the address by reveal either.
func TestAddressOpeningPlanRefusesAnOldKeyBoundElsewhere(t *testing.T) {
	w := retiredIdentityWallet(t)
	keys := wallet.RegisteredKeys{BoundElsewhere: [][common.AddressLength]byte{w.IdentityKeys[0].ByteValue, w.IdentityKeys[1].ByteValue}}
	if _, err := Make(w, keys, false, retiredSchemes); err == nil || !strings.Contains(err.Error(), "bound to another identity") {
		t.Fatalf("an address reveal with an old key bound elsewhere was planned: %v", err)
	}
}

// mixedIdentityWallet is a wallet whose address commits to a primary key of
// a retired scheme and a secondary key of the scheme still in force: the
// chain replaced its primary scheme before the account opened (stage 2B
// final re-review I-2).
func mixedIdentityWallet(t *testing.T) *wallet.Wallet {
	t.Helper()
	w := wallet.EmptyWallet(1, retiredSchemes[0], common.SigName2())
	w.HomePath = t.TempDir()
	w.SetPassword("plan-test-password")
	w.Iv = wallet.GenerateNewIv()
	phrase, err := wallet.NewMnemonic24()
	if err != nil {
		t.Fatal(err)
	}
	if err := w.RestoreSecretKeyFromMnemonic(string(phrase), true); err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	a1, err := wallet.GenerateNewAccountFromSeed(w, common.SigName(), true)
	if err != nil {
		t.Fatal(err)
	}
	w.Account1, w.SigName = a1, common.SigName()
	if w.Account2.Address.ByteValue != w.IdentityKeys[1].ByteValue || w.Account1.Address.ByteValue == w.IdentityKeys[0].ByteValue {
		t.Fatal("setup: want one retired and one in-force identity key")
	}
	return &w
}

// Stage 2C task 1, I-2: consensus opens a mixed-scheme address by an address
// reveal signed with its RETIRED key; the client must not be stricter. The
// plan signs with the retired key in both pause states.
func TestAddressOpeningPlanOfAMixedSchemeAddressSignsWithTheRetiredKey(t *testing.T) {
	w := mixedIdentityWallet(t)
	for _, primaryPaused := range []bool{false, true} {
		p, err := Make(w, wallet.RegisteredKeys{}, primaryPaused, retiredSchemes)
		if err != nil {
			t.Fatalf("primary paused %v: a mixed-scheme address was refused an address reveal: %v", primaryPaused, err)
		}
		if !p.AddressMode || p.OldScheme != retiredSchemes[0] {
			t.Fatalf("primary paused %v: planned with old scheme %q, want the retired %q", primaryPaused, p.OldScheme, retiredSchemes[0])
		}
		if p.Partner.ByteValue != w.IdentityKeys[1].ByteValue {
			t.Fatalf("primary paused %v: the partner is not the in-force identity key", primaryPaused)
		}
	}
}

func TestAfterSpareReplacementAndPrimaryPause(t *testing.T) {
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("recovery-test")
	defer w.Wipe()
	if err := w.GenerateIdentityAccounts(); err != nil {
		t.Fatal(err)
	}
	if err := w.EnableFileRecovery(); err != nil {
		t.Fatal(err)
	}
	c, err := w.RecoveryCommitmentAddress(0)
	if err != nil {
		t.Fatal(err)
	}
	keys := wallet.RegisteredKeys{AnyPrimary: true, AnySecondary: true, RecoveryCommit: c}
	p, err := Make(&w, keys, true, nil)
	if err != nil || p.SlotPrimary || p.NewKey.Address != w.Account2.PublicKey.Address {
		t.Fatalf("live spare recovery: %v", err)
	}
	keys.RecoveryCommit = common.Address{}
	if _, err := Make(&w, keys, true, nil); err == nil {
		t.Fatal("recovery without a prior commitment")
	}
}
