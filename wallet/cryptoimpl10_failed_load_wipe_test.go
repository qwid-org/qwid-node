package wallet

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// CRYPTOIMPL-10: a load that fails after it unlocked anything - here the
// spare key's blob does not decrypt, or checkHeldKeys refuses a file whose
// spare public side belongs to another wallet - leaves nothing behind: the
// password, its derived key and every secret key it decrypted are wiped
// (the caller never gets the wallet, so nobody else could wipe it).
func TestFailedLoadWipesWhatItUnlocked(t *testing.T) {
	other := legacyArchiveWallet(t, 231)
	if err := other.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		damage func(f *Wallet)
	}{
		{"spare blob does not decrypt", func(f *Wallet) {
			f.Account2.EncryptedSecretKey[len(f.Account2.EncryptedSecretKey)-1] ^= 1
		}},
		{"spare public side of another wallet", func(f *Wallet) {
			f.Account2.Address, f.Account2.PublicKey = other.Account2.Address, other.Account2.PublicKey
		}},
	}
	for i, c := range cases {
		w := legacyArchiveWallet(t, uint8(232+i))
		if err := w.StoreJSON(); err != nil {
			t.Fatal(err)
		}
		rewriteWalletFile(t, w, c.damage)
		path := filepath.Join(w.HomePath, fmt.Sprintf("wallet%d.json", w.WalletNumber))
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var f Wallet
		if err := json.Unmarshal(data, &f); err != nil {
			t.Fatal(err)
		}
		f.HomePath, f.WalletNumber = w.HomePath, w.WalletNumber
		// The load works on f itself: whatever it unlocked is wiped there.
		got := &f
		loaded, err := loadWalletFromStruct(got, path, w.HomePath, []byte("test-password-123"), w.SigName, w.SigName2, nil)
		if err == nil || loaded != nil {
			t.Fatalf("%s: the damaged file loaded", c.name)
		}
		if got.password != nil || got.passwordBytes != nil {
			t.Errorf("%s: the failed load (%v) left its password in memory", c.name, err)
			continue
		}
		if got.Account1.secretKey.ByteValue != nil || got.Account2.secretKey.ByteValue != nil {
			t.Errorf("%s: the failed load (%v) left a decrypted secret key in memory", c.name, err)
			continue
		}
		t.Logf("%s: refused and wiped: %v", c.name, err)
	}
}
