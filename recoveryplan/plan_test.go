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
	w := wallet.NewTestRecoveryWallet(bytes.Repeat([]byte{7}, 64), bytes.Repeat([]byte{3}, common.PubKeyLength(false)))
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
	w := wallet.NewTestRecoveryWallet(bytes.Repeat([]byte{7}, 64), bytes.Repeat([]byte{3}, common.PubKeyLength(false)))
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
	w := wallet.NewTestRecoveryWallet(bytes.Repeat([]byte{7}, 64), bytes.Repeat([]byte{3}, common.PubKeyLength(false)))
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
	w := wallet.NewTestRecoveryWallet(bytes.Repeat([]byte{7}, 64), bytes.Repeat([]byte{3}, common.PubKeyLength(false)))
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

// Stage 2B (design section 6): an address opening reveals one of the two keys
// the address commits to and names the other key's id, so that the pair makes
// the address - whichever slot's key the live scheme lets the wallet use.
func TestAddressOpeningPlanNamesThePartner(t *testing.T) {
	w := identityWallet(t)
	for _, primaryPaused := range []bool{false, true} {
		p, err := Make(w, wallet.RegisteredKeys{}, primaryPaused, nil)
		if err != nil {
			t.Fatal(err)
		}
		r, err := transactionsDefinition.ParseAddressReveal(p.RevealOptData())
		if err != nil {
			t.Fatal(err)
		}
		oldID, err := common.PubKeyToAddress(r.OldPub, true)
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
	w := identityWallet(t)
	c0, _ := w.RecoveryCommitmentAddress(0)
	recovery := wallet.RegisteredKeys{HasSecondary: true, AnySecondary: true, RecoveryCommit: c0}
	for name, keys := range map[string]wallet.RegisteredKeys{"address opening": {}, "recovery": recovery} {
		p, err := Make(w, keys, false, nil)
		if err != nil {
			t.Fatalf("%s: setup: %v", name, err)
		}
		keys.BoundElsewhere = [][common.AddressLength]byte{p.NewKey.Address.ByteValue}
		if _, err := Make(w, keys, false, nil); err == nil || !strings.Contains(err.Error(), "bound to another identity") {
			t.Fatalf("%s: a recovery into a key bound elsewhere was planned: %v", name, err)
		}
	}
}
