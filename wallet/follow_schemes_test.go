package wallet

import (
	"bytes"
	"testing"
)

// TestFollowSchemesRestoresArchivedKeyAfterRewind: a block replaced a slot's
// scheme, the wallet took a key of the new one, and a rewind then abandoned
// that block (report audit/2026-12-20/fork-vote.md). The wallet must sign
// again with the key it held before - the archived one, also when the phrase
// would derive another (a random or migrated key) - or the node's nonces stop
// counting until it is restarted.
func TestFollowSchemesRestoresArchivedKeyAfterRewind(t *testing.T) {
	for _, tc := range []struct {
		name      string
		primary   bool
		newScheme string
	}{
		{"spare", false, "ML-DSA-44"},
		{"primary", true, "ML-DSA-65"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mnemonic, err := NewMnemonic24()
			if err != nil {
				t.Fatal(err)
			}
			w := newSeedTestWallet(t, 225)
			if err := w.SetMnemonic(mnemonic); err != nil {
				t.Fatal(err)
			}
			fillAccountsFromSeed(t, w)
			old := w.GetSigName(tc.primary)
			// The key in force is one the phrase does not derive, archived as
			// every load archives the keys it holds.
			held, err := GenerateNewAccount(*w, old)
			if err != nil {
				t.Fatal(err)
			}
			if tc.primary {
				w.Account1 = held
			} else {
				w.Account2 = held
			}
			w.normalizeAccountRoles()
			w.setArchivedAccount(old, held)
			heldPub := append([]byte(nil), held.PublicKey.GetBytes()...)

			if err := w.AddNewEncryptionToActiveWallet(tc.newScheme, tc.primary); err != nil {
				t.Fatal(err)
			}
			if w.GetSigName(tc.primary) != tc.newScheme {
				t.Fatalf("the wallet did not take the new scheme: %s", w.GetSigName(tc.primary))
			}

			changed, err := w.FollowSchemes(back(w, tc.primary, old))
			if err != nil {
				t.Fatal(err)
			}
			if !changed {
				t.Fatal("FollowSchemes reported no change")
			}
			if got := w.GetSigName(tc.primary); got != old {
				t.Fatalf("slot runs %s after the rewind, want %s", got, old)
			}
			acc := w.Account2
			if tc.primary {
				acc = w.Account1
			}
			if !bytes.Equal(acc.PublicKey.GetBytes(), heldPub) {
				t.Fatal("the wallet does not hold the key it held before the abandoned block")
			}
			sig, err := w.Sign([]byte("QWID follow schemes"), tc.primary)
			if err != nil {
				t.Fatalf("the restored key does not sign: %v", err)
			}
			n1, n2 := back(w, tc.primary, old)
			if !Verify([]byte("QWID follow schemes"), sig.GetBytes(), heldPub, n1, n2, false, false) {
				t.Fatal("the restored key's signature does not verify under the held key")
			}

			again, err := w.FollowSchemes(w.SigName, w.SigName2)
			if err != nil || again {
				t.Fatalf("FollowSchemes on the schemes in force changed something: %v %v", again, err)
			}
		})
	}
}

// back gives the two scheme names with the slot of primary set to name.
func back(w *Wallet, primary bool, name string) (string, string) {
	if primary {
		return name, w.SigName2
	}
	return w.SigName, name
}
