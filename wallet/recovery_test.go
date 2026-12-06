package wallet

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
)

func recoveryWallet(seedByte, addrByte byte) *Wallet {
	w := &Wallet{seed: bytes.Repeat([]byte{seedByte}, 64)}
	w.MainAddress.ByteValue[0] = addrByte
	return w
}

func TestRecoverySecretIsDeterministicAndIndexed(t *testing.T) {
	w := recoveryWallet(7, 1)
	s0, err := w.RecoverySecret(0)
	if err != nil || len(s0) != common.RecoverySecretLength {
		t.Fatalf("secret: %v len %d", err, len(s0))
	}
	again, _ := w.RecoverySecret(0)
	s1, _ := w.RecoverySecret(1)
	if !bytes.Equal(s0, again) || bytes.Equal(s0, s1) {
		t.Fatal("secret not deterministic per index")
	}
	if other, _ := recoveryWallet(7, 2).RecoverySecret(0); bytes.Equal(s0, other) {
		t.Fatal("two identities from one phrase share a secret")
	}
	if r, _ := w.RandaoSeed(0); bytes.Equal(r, s0) {
		t.Fatal("recovery secret collides with the RANDAO seed domain")
	}
}

// A scheme break may reveal secret keys, never the phrase: no fallback.
func TestRecoverySecretRequiresThePhrase(t *testing.T) {
	if _, err := (&Wallet{}).RecoverySecret(0); err == nil {
		t.Fatal("a phrase-less wallet produced a recovery secret")
	}
}

func TestFindRecoveryIndex(t *testing.T) {
	w := recoveryWallet(7, 1)
	c3, _ := w.RecoveryCommitmentAddress(3)
	n, err := w.FindRecoveryIndex(c3, 10)
	if err != nil || n != 3 {
		t.Fatalf("found %d, %v; want 3", n, err)
	}
	var unknown common.Address
	unknown.ByteValue[5] = 9
	if _, err := w.FindRecoveryIndex(unknown, 10); err == nil {
		t.Fatal("an unknown commitment was matched")
	}
}

// Opening an old account means signing with a key its address came from,
// whichever scheme that was - possibly one the chain no longer uses, so the
// wallet no longer holds it as Account1/Account2. The phrase rederives it. A
// wallet with identity keys signs with the live slot's identity key; one
// from before them, with the key its address is the hash of.
func TestSignWithAddressKeyFindsTheKeyBehindTheAddress(t *testing.T) {
	w := &Wallet{seed: bytes.Repeat([]byte{7}, 64)}
	w.SetPassword("harness-password")
	w.Iv = GenerateNewIv()
	old, err := GenerateNewAccountFromSeed(*w, common.SigName(), true)
	if err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	old2, err := GenerateNewAccountFromSeed(*w, common.SigName2(), false)
	if err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	msg := []byte("open me")
	schemes := []string{common.SigName2(), common.SigName()}
	check := func(name string, primaryPaused bool, want Account, wantScheme string) {
		t.Helper()
		scheme, pub, sig, err := w.SignWithAddressKey(msg, schemes, primaryPaused)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if scheme != wantScheme || !bytes.Equal(pub, want.PublicKey.GetBytes()) {
			t.Fatalf("%s: found %s key %x, want the %s key", name, scheme, pub[:4], wantScheme)
		}
		var v oqs.Signature
		defer v.Clean()
		if err := v.Init(scheme, nil); err != nil {
			t.Fatal(err)
		}
		if ok, err := v.Verify(msg, sig, pub); err != nil || !ok {
			t.Fatalf("%s: the signature does not verify against the address key", name)
		}
	}

	// Legacy: no identity keys, the address is the hash of one key.
	w.MainAddress = old.Address
	check("legacy address", false, old, common.SigName())

	// Identity keys: the live slot's key.
	w.IdentityKeys = [2]common.Address{old.Address, old2.Address}
	w.MainAddress = common.IdentityAddress(old.Address, old2.Address)
	check("primary live", false, old, common.SigName())
	check("primary paused", true, old2, common.SigName2())

	w.IdentityKeys = [2]common.Address{}
	w.MainAddress.ByteValue[0] ^= 1
	if _, _, _, err := w.SignWithAddressKey(msg, []string{common.SigName()}, false); err == nil {
		t.Fatal("signed although no key makes the address")
	}
}
