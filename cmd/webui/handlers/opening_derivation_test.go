package handlers

import (
	"errors"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/wallet"
)

func phraseTestWallet(t *testing.T) *wallet.Wallet {
	t.Helper()
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("opening-derivation-password")
	acc, err := wallet.GenerateNewAccount(w, common.SigName())
	if err != nil {
		t.Skipf("cannot build wallet: %v", err)
	}
	w.Account1 = acc
	acc2, err := wallet.GenerateNewAccount(w, common.SigName2())
	if err != nil {
		t.Skipf("cannot build wallet: %v", err)
	}
	w.Account2 = acc2
	w.SetMainAddressFromLiveScheme(false)
	phrase, err := wallet.NewMnemonic24()
	if err != nil {
		t.Fatal(err)
	}
	if err := w.SetMnemonic(phrase); err != nil {
		t.Fatal(err)
	}
	return &w
}

// Stage 2A (GENESIS-02): the node says the identity has no key and no
// commitment, so the registration would open the account - but the wallet's
// recovery commitment cannot be derived (no ChainTag). The web UI must refuse
// the opening rather than send it without C_0, which would leave a phrase
// wallet without recovery for good.
func TestWebUIOpeningRefusedWhenRecoveryDerivationFails(t *testing.T) {
	wl := phraseTestWallet(t)
	common.ClearChainTagForTest(t)
	spare, rec, ok, err := openingCommitmentsFromPUBA(wl, []byte(`{}`), true)
	if !errors.Is(err, common.ErrChainTagUnset) {
		t.Fatalf("opening commitments without the tag: err %v", err)
	}
	if ok || rec != nil || spare != (common.Address{}) {
		t.Fatalf("commitments returned with the error: spare %v rec %x ok %v", spare, rec, ok)
	}

	// With the tag the same wallet opens with its recovery commitment.
	common.SetChainTagForTest(t, [32]byte{0x7E, 0x57})
	_, rec, ok, err = openingCommitmentsFromPUBA(wl, []byte(`{}`), true)
	if err != nil || !ok || len(rec) != common.AddressLength {
		t.Fatalf("opening with the tag: rec %x ok %v err %v", rec, ok, err)
	}
}

// Final review M1: a PUBA reply that does not parse ("Timeout", an error
// text) says nothing about the identity's keys. The opening must be refused
// with a clear message - sending it as a plain self-registration would open
// the account without its spare and recovery commitments.
func TestWebUIOpeningRefusedWhenNodeDoesNotAnswerPUBA(t *testing.T) {
	wl := phraseTestWallet(t)
	common.SetChainTagForTest(t, [32]byte{0x7E, 0x57})
	for _, reply := range [][]byte{[]byte("Timeout"), nil, []byte("request not sent: node unreachable")} {
		spare, rec, ok, err := openingCommitmentsFromPUBA(wl, reply, true)
		if err == nil || !strings.Contains(err.Error(), "node did not answer which keys are registered - try again") {
			t.Fatalf("PUBA reply %q: err %v", reply, err)
		}
		if ok || rec != nil || spare != (common.Address{}) {
			t.Fatalf("PUBA reply %q: commitments returned with the error", reply)
		}
	}
	// The account already open (commitments on record): no opening, no error.
	if _, _, ok, err := openingCommitmentsFromPUBA(wl, []byte(`{"spareCommit":"`+strings.Repeat("ab", common.AddressLength)+`"}`), true); ok || err != nil {
		t.Fatalf("account already open: ok %v err %v", ok, err)
	}
}
