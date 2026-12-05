package qtwidgets

import (
	"errors"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/wallet"
)

// Stage 2A (GENESIS-02): the Qt wallet must not open a phrase wallet's
// account without its recovery commitment when that cannot be derived (no
// ChainTag): the send is refused instead.
func TestGUIOpeningRefusedWhenRecoveryDerivationFails(t *testing.T) {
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

	common.ClearChainTagForTest(t)
	spare, rec, ok, err := openingCommitmentsFromPUBA(&w, []byte(`{}`), true)
	if !errors.Is(err, common.ErrChainTagUnset) {
		t.Fatalf("opening commitments without the tag: err %v", err)
	}
	if ok || rec != nil || spare != (common.Address{}) {
		t.Fatalf("commitments returned with the error: spare %v rec %x ok %v", spare, rec, ok)
	}

	common.SetChainTagForTest(t, [32]byte{0x7E, 0x57})
	_, rec, ok, err = openingCommitmentsFromPUBA(&w, []byte(`{}`), true)
	if err != nil || !ok || len(rec) != common.AddressLength {
		t.Fatalf("opening with the tag: rec %x ok %v err %v", rec, ok, err)
	}

	// Final review M1: a PUBA reply that does not parse refuses the opening
	// instead of sending it without commitments.
	if _, rec, ok, err = openingCommitmentsFromPUBA(&w, []byte("Timeout"), true); err == nil ||
		!strings.Contains(err.Error(), "node did not answer which keys are registered - try again") || ok || rec != nil {
		t.Fatalf("PUBA timeout: rec %x ok %v err %v", rec, ok, err)
	}
}
