package wallet

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// Stage 2B (design sections 1 and 8): a wallet's address is the identity of
// its two keys, IdentityAddress(IdentityKeys[0], IdentityKeys[1]), whatever
// scheme is paused when it is created, and the key ids are kept in the file.

func identityTestWallet(t *testing.T, number uint8) *Wallet {
	t.Helper()
	w := newSeedTestWallet(t, number)
	mnemonic, err := NewMnemonic24()
	if err != nil {
		t.Fatal(err)
	}
	if err := w.SetMnemonic(mnemonic); err != nil {
		t.Fatal(err)
	}
	fillAccountsFromSeed(t, w)
	w.SetIdentityFromAccounts()
	return w
}

func TestWalletAddressIsTheIdentityOfItsTwoKeys(t *testing.T) {
	w := identityTestWallet(t, 220)
	want := common.IdentityAddress(w.Account1.Address, w.Account2.Address)
	if w.IdentityKeys[0].ByteValue != w.Account1.Address.ByteValue || w.IdentityKeys[1].ByteValue != w.Account2.Address.ByteValue {
		t.Fatalf("identity keys %v, want the two accounts' key ids", w.IdentityKeys)
	}
	if w.MainAddress.ByteValue != want.ByteValue {
		t.Fatalf("address %s, want IdentityAddress of the two keys %s", w.MainAddress.GetHex(), want.GetHex())
	}
	if w.MainAddress.ByteValue == w.Account1.Address.ByteValue || w.MainAddress.ByteValue == w.Account2.Address.ByteValue {
		t.Fatal("the address is one key's id")
	}
	if w.Account1.PublicKey.MainAddress != w.MainAddress || w.Account2.PublicKey.MainAddress != w.MainAddress {
		t.Fatal("both keys must name the identity")
	}

	if err := w.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadJSONFromDir(w.HomePath, 220, "test-password-123", w.SigName, w.SigName2)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.IdentityKeys != w.IdentityKeys || loaded.MainAddress.ByteValue != w.MainAddress.ByteValue {
		t.Fatalf("after a reload: keys %+v address %s, stored %+v %s", loaded.IdentityKeys, loaded.MainAddress.GetHex(), w.IdentityKeys, w.MainAddress.GetHex())
	}
}

func TestRestoredWalletAddressIsTheIdentityOfItsKeys(t *testing.T) {
	w := newSeedTestWallet(t, 221)
	mnemonic, err := NewMnemonic24()
	if err != nil {
		t.Fatal(err)
	}
	if err := w.RestoreSecretKeyFromMnemonic(string(mnemonic), true); err != nil {
		t.Fatal(err)
	}
	if w.IdentityKeys[0].ByteValue != w.Account1.Address.ByteValue || w.IdentityKeys[1].ByteValue != w.Account2.Address.ByteValue {
		t.Fatal("a restore did not record the identity keys")
	}
	if w.MainAddress.ByteValue != common.IdentityAddress(w.Account1.Address, w.Account2.Address).ByteValue {
		t.Fatal("a restore did not set the identity address")
	}
}

// The opening encloses the key of the live slot and names the other identity
// key as its partner; C_0 rides along for a phrase wallet.
func TestOpeningData(t *testing.T) {
	common.SetChainTagForTest(t, deriveTagA)
	w := identityTestWallet(t, 222)
	c0, err := w.RecoveryCommitmentAddress(0)
	if err != nil {
		t.Fatal(err)
	}
	key, partner, rec, err := w.OpeningData(false, true)
	if err != nil || key.Address != w.Account1.Address || !key.Primary || partner.ByteValue != w.Account2.Address.ByteValue {
		t.Fatalf("primary live: key %s partner %s err %v", key.Address.GetHex(), partner.GetHex(), err)
	}
	if rec == nil || *rec != c0 {
		t.Fatal("a phrase wallet's opening carries no C_0")
	}
	if !common.ProvesIdentity(w.MainAddress, key.Address, partner) {
		t.Fatal("the opening key and partner do not make the wallet's address")
	}
	key, partner, _, err = w.OpeningData(true, false)
	if err != nil || key.Address != w.Account2.Address || key.Primary || partner.ByteValue != w.Account1.Address.ByteValue {
		t.Fatalf("primary paused: key %s partner %s err %v", key.Address.GetHex(), partner.GetHex(), err)
	}
	if !common.ProvesIdentity(w.MainAddress, key.Address, partner) {
		t.Fatal("the second key and its partner do not make the wallet's address")
	}

	// Without the ChainTag a phrase wallet sends nothing (stage 2A).
	common.ClearChainTagForTest(t)
	if _, _, _, err := w.OpeningData(false, true); !errors.Is(err, common.ErrChainTagUnset) {
		t.Fatalf("opening without a tag: %v", err)
	}

	// A key that is not one the address commits to (a scheme replaced since
	// creation) cannot open; the other slot's still can.
	common.SetChainTagForTest(t, deriveTagA)
	w.Account1.Address.ByteValue[0] ^= 0xFF
	w.Account1.PublicKey.Address = w.Account1.Address
	if key, _, _, err := w.OpeningData(false, true); err != nil || key.Address != w.Account2.Address {
		t.Fatalf("with the live key not an identity key: key %s err %v", key.Address.GetHex(), err)
	}
	w.Account2.Address.ByteValue[0] ^= 0xFF
	w.Account2.PublicKey.Address = w.Account2.Address
	if _, _, _, err := w.OpeningData(false, true); err == nil {
		t.Fatal("an opening was built from keys the address does not commit to")
	}
}

// Fix round 1: a key of a paused slot opens with P only - a paused scheme
// sets no recovery commitment.
func TestOpeningDataOmitsCForAPausedSlotsKey(t *testing.T) {
	common.SetChainTagForTest(t, deriveTagA)
	w := identityTestWallet(t, 224)
	// The live slot's key is not an identity key; the other slot's is paused.
	w.Account1.Address.ByteValue[0] ^= 0xFF
	w.Account1.PublicKey.Address = w.Account1.Address
	key, _, rec, err := w.OpeningData(false, true)
	if err != nil || key.Primary || rec != nil {
		t.Fatalf("an opening by the paused secondary's key: primary %v rec %v err %v", key.Primary, rec, err)
	}
	key, _, rec, err = w.OpeningData(true, false)
	if err != nil || key.Primary || rec == nil {
		t.Fatalf("an opening by the live secondary's key: primary %v rec %v err %v", key.Primary, rec, err)
	}
}

func TestOpeningDataWithoutPhrase(t *testing.T) {
	common.ClearChainTagForTest(t)
	w := newSeedTestWallet(t, 223)
	acc, err := GenerateNewAccount(*w, w.SigName)
	if err != nil {
		t.Fatal(err)
	}
	w.Account1 = acc
	acc2, err := GenerateNewAccount(*w, w.SigName2)
	if err != nil {
		t.Fatal(err)
	}
	w.Account2 = acc2
	w.SetIdentityFromAccounts()
	key, partner, rec, err := w.OpeningData(false, true)
	if err != nil || rec != nil || key.Address != w.Account1.Address || partner.ByteValue != w.Account2.Address.ByteValue {
		t.Fatalf("phrase-less opening: key %s partner %s rec %v err %v", key.Address.GetHex(), partner.GetHex(), rec, err)
	}
}

// Restored (fix round 1, from the removed TestOpeningCommitmentsOmits...):
// with the ChainTag SET a phrase-less wallet still opens, without C.
func TestOpeningDataWithoutPhraseTagSet(t *testing.T) {
	common.SetChainTagForTest(t, deriveTagA)
	w := newSeedTestWallet(t, 225)
	acc, err := GenerateNewAccount(*w, w.SigName)
	if err != nil {
		t.Fatal(err)
	}
	w.Account1 = acc
	acc2, err := GenerateNewAccount(*w, w.SigName2)
	if err != nil {
		t.Fatal(err)
	}
	w.Account2 = acc2
	w.SetIdentityFromAccounts()
	if _, _, rec, err := w.OpeningData(false, true); err != nil || rec != nil {
		t.Fatalf("phrase-less opening with the tag set: rec %v err %v", rec, err)
	}
}

// Restored (fix round 1, from the removed TestOpeningCommitments): an identity
// that already has any commitment gets no opening; one without gets P and C.
func TestOpeningFromPUBA(t *testing.T) {
	common.SetChainTagForTest(t, deriveTagA)
	w := identityTestWallet(t, 226)
	c := "0505050505050505050505050505050505050505"
	for _, field := range []string{"recoveryCommit", "recoveryPending", "spareCommit", "sparePending"} {
		spare, rec, ok, err := OpeningFromPUBA(w, []byte(`{"`+field+`":"`+c+`"}`), true, false, true)
		if err != nil || ok || rec != nil || spare != (common.Address{}) {
			t.Errorf("%s set: an opening was built (ok %v rec %x err %v)", field, ok, rec, err)
		}
	}
	spare, rec, ok, err := OpeningFromPUBA(w, []byte(`{}`), true, false, true)
	if err != nil || !ok || spare.ByteValue != w.IdentityKeys[1].ByteValue || len(rec) != common.AddressLength {
		t.Fatalf("fresh identity: spare %s rec %x ok %v err %v", spare.GetHex(), rec, ok, err)
	}
	if _, _, ok, err := OpeningFromPUBA(w, []byte("Timeout"), true, false, true); err == nil || ok {
		t.Fatal("an unparsable PUBA reply built an opening")
	}
	// The secondary's key while the secondary is paused: P only.
	if spare, rec, ok, err := OpeningFromPUBA(w, []byte(`{}`), false, true, true); err != nil || !ok || rec != nil ||
		spare.ByteValue != w.IdentityKeys[0].ByteValue {
		t.Fatalf("the paused secondary's opening: spare %s rec %x ok %v err %v", spare.GetHex(), rec, ok, err)
	}
}
