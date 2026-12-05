package wallet

import (
	"bytes"
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

var (
	deriveTagA = [32]byte{0xA1, 0x01}
	deriveTagB = [32]byte{0xB2, 0x02}
)

// Stage 2A (GENESIS-02): the same phrase commits to different recovery
// secrets on each network, so a secret revealed on one is useless on another.
func TestRecoverySecretDiffersPerTag(t *testing.T) {
	w := recoveryWallet(7, 1)
	common.SetChainTagForTest(t, deriveTagA)
	a, err := w.RecoverySecret(0)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := w.RecoveryCommitmentAddress(0)
	common.SetChainTagForTest(t, deriveTagB)
	b, err := w.RecoverySecret(0)
	if err != nil {
		t.Fatal(err)
	}
	cb, _ := w.RecoveryCommitmentAddress(0)
	if bytes.Equal(a, b) || ca == cb {
		t.Fatal("one phrase gave the same recovery secret on two networks")
	}
	common.SetChainTagForTest(t, deriveTagA)
	if again, _ := w.RecoverySecret(0); !bytes.Equal(a, again) {
		t.Fatal("the secret of a network changed between derivations")
	}
}

// Stage 2A (GENESIS-07): RANDAO seeds are per network too.
func TestRandaoSeedDiffersPerTag(t *testing.T) {
	for _, w := range []*Wallet{{seed: bytes.Repeat([]byte{7}, 64)}} {
		common.SetChainTagForTest(t, deriveTagA)
		a, err := w.RandaoSeed(10)
		if err != nil {
			t.Fatal(err)
		}
		common.SetChainTagForTest(t, deriveTagB)
		b, err := w.RandaoSeed(10)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(a, b) {
			t.Fatal("one wallet gave the same RANDAO seed on two networks")
		}
	}
}

func TestRecoverySecretRefusedWithoutTag(t *testing.T) {
	common.ClearChainTagForTest(t)
	w := recoveryWallet(7, 1)
	if s, err := w.RecoverySecret(0); !errors.Is(err, common.ErrChainTagUnset) || s != nil {
		t.Fatalf("derived %x, %v without a tag", s, err)
	}
	if _, err := w.RecoveryCommitmentAddress(0); !errors.Is(err, common.ErrChainTagUnset) {
		t.Fatalf("commitment without a tag: %v", err)
	}
	// "No phrase" stays "no phrase" whatever the tag: it is the one error
	// callers may treat as "open without a recovery commitment".
	if _, err := (&Wallet{}).RecoverySecret(0); !errors.Is(err, ErrNoRecoveryPhrase) {
		t.Fatalf("phrase-less wallet: %v, want ErrNoRecoveryPhrase", err)
	}
}

func TestRandaoSeedRefusedWithoutTag(t *testing.T) {
	common.ClearChainTagForTest(t)
	w := &Wallet{seed: bytes.Repeat([]byte{7}, 64)}
	if s, err := w.RandaoSeed(10); !errors.Is(err, common.ErrChainTagUnset) || s != nil {
		t.Fatalf("derived %x, %v without a tag", s, err)
	}
}

// Only "this wallet has no phrase" opens an account without a recovery
// commitment. Any other failure - the unset tag above all - must stop the
// opening: sent without C_0, the account would lose recovery for good.
func TestOpeningCommitmentsOmitsRecoveryOnlyWithoutPhrase(t *testing.T) {
	nophrase := &Wallet{}
	nophrase.Account2.Address.ByteValue[0] = 0x22
	for _, set := range []bool{true, false} {
		if set {
			common.SetChainTagForTest(t, deriveTagA)
		} else {
			common.ClearChainTagForTest(t)
		}
		spare, rec, ok, err := nophrase.OpeningCommitments(RegisteredKeys{}, true)
		if err != nil || !ok || rec != nil || spare != nophrase.Account2.Address {
			t.Fatalf("phrase-less opening (tag set %v): spare %v rec %x ok %v err %v", set, spare, rec, ok, err)
		}
	}

	w := recoveryWallet(7, 1)
	w.Account2.Address.ByteValue[0] = 0x22
	common.ClearChainTagForTest(t)
	spare, rec, ok, err := w.OpeningCommitments(RegisteredKeys{}, true)
	if !errors.Is(err, common.ErrChainTagUnset) {
		t.Fatalf("phrase wallet without a tag: err %v", err)
	}
	if ok || rec != nil || spare != (common.Address{}) {
		t.Fatalf("commitments returned with the error: spare %v rec %x ok %v", spare, rec, ok)
	}

	common.SetChainTagForTest(t, deriveTagA)
	c0, _ := w.RecoveryCommitmentAddress(0)
	_, rec, ok, err = w.OpeningCommitments(RegisteredKeys{}, true)
	if err != nil || !ok || !bytes.Equal(rec, c0.GetBytes()) {
		t.Fatalf("phrase wallet with a tag: rec %x ok %v err %v", rec, ok, err)
	}
}
