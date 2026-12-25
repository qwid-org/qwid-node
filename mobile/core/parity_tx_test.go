//go:build !windows

package core_test

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/keyactions"
	"github.com/qwid-org/qwid-node/mobile/core"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

// sameButSignature compares the core's wire bytes with the node's encoding of
// its own transaction, and checks the core's signature the way the node does.
func sameButSignature(t *testing.T, got *core.Tx, want transactionsDefinition.Transaction, pub []byte, primaryPaused bool) {
	t.Helper()
	if got.Hash != [32]byte(want.Hash) {
		t.Fatalf("hash %x, the node's %x", got.Hash, [32]byte(want.Hash))
	}
	if got.Gas != want.GasUsage {
		t.Fatalf("gas %d, the node's %d", got.Gas, want.GasUsage)
	}
	fee, err := want.CalcFee()
	if err != nil || got.Fee != fee {
		t.Fatalf("fee %d, the node's %d (%v)", got.Fee, fee, err)
	}
	if got.Height != want.Height {
		t.Fatal("height")
	}
	// The node decodes the core's bytes into the same transaction...
	dec, left, err := (&transactionsDefinition.Transaction{}).GetFromBytes(got.Bytes)
	if err != nil || len(left) != 0 {
		t.Fatalf("the node cannot decode the core's bytes: %v, %d left", err, len(left))
	}
	if !dec.HashMatchesBody() {
		t.Fatal("the decoded hash is not the hash of its body")
	}
	if !bytes.Equal(dec.GetBytes(), got.Bytes) {
		t.Fatal("the node re-encodes the core's bytes differently")
	}
	// ...which differs from the node's own only in the (randomized) signature.
	sig := dec.Signature
	dec.Signature = want.Signature
	if !bytes.Equal(dec.GetBytes(), want.GetBytes()) {
		t.Fatalf("bytes differ from the node's:\ncore %x\nnode %x", dec.GetBytes(), want.GetBytes())
	}
	msg, err := common.SigningMessage(common.KindTx, got.Hash[:])
	if err != nil {
		t.Fatal(err)
	}
	if !wallet.Verify(msg, sig.GetBytes(), pub, common.SigName(), common.SigName2(), primaryPaused, !primaryPaused) {
		t.Fatal("the node does not verify the core's signature")
	}
	wantFlag := byte(0)
	if primaryPaused {
		wantFlag = 1
	}
	if sig.GetBytes()[0] != wantFlag {
		t.Fatalf("signed in slot %d", sig.GetBytes()[0])
	}
}

func TestTransferParity(t *testing.T) {
	common.SetChainTagForTest(t, testTag)
	var r1, r2 common.Address
	r1.Init(rnd(t, 20))
	r2.Init(bytes.Repeat([]byte{0xAB}, 20))
	for pi, p := range phrases[:2] {
		nw := nodeWallet(t, p)
		w, err := core.OpenWallet(testNet(t, false), []byte(p))
		if err != nil {
			t.Fatal(err)
		}
		defer w.Close()
		pub, _ := w.PublicKeys()
		for _, to := range []common.Address{r1, r2} {
			for _, amount := range []int64{1, 150000000, 1<<62 + 12345} {
				for _, price := range []int64{1, 10, 100000} {
					height, at, nonce := int64(4557+pi), int64(1797100000), int64(64999-pi)
					want := transactionsDefinition.Transaction{
						TxData:  transactionsDefinition.TxData{Recipient: to, Amount: amount},
						TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: nw.MainAddress, SendingTime: at, Nonce: nonce},
						Height:  height, GasPrice: price,
					}
					want.GasUsage = want.GasUsageEstimate()
					if err := want.CalcHashAndSet(); err != nil {
						t.Fatal(err)
					}
					if err := want.SignTx(nw, true); err != nil {
						t.Fatal(err)
					}
					got, err := w.Transfer(addr20(to), amount, price, height, at, nonce)
					if err != nil {
						t.Fatal(err)
					}
					sameButSignature(t, got, want, pub, false)
					if got.Gas != 30000 {
						t.Fatal("a plain transfer declares", got.Gas)
					}
				}
			}
		}
	}
}

func TestTransferSignedBySecondaryWhilePrimaryPaused(t *testing.T) {
	common.SetChainTagForTest(t, testTag)
	nw := nodeWallet(t, phrases[0])
	w, err := core.OpenWallet(testNet(t, true), []byte(phrases[0]))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	var to common.Address
	to.Init(rnd(t, 20))
	want := transactionsDefinition.Transaction{
		TxData:  transactionsDefinition.TxData{Recipient: to, Amount: 5},
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: nw.MainAddress, SendingTime: 9, Nonce: 3},
		Height:  77, GasPrice: 10,
	}
	want.GasUsage = want.GasUsageEstimate()
	want.CalcHashAndSet()
	if err := want.SignTx(nw, false); err != nil {
		t.Fatal(err)
	}
	got, err := w.Transfer(addr20(to), 5, 10, 77, 9, 3)
	if err != nil {
		t.Fatal(err)
	}
	_, pub2 := w.PublicKeys()
	sameButSignature(t, got, want, pub2, true)
}

func TestOpeningParity(t *testing.T) {
	common.SetChainTagForTest(t, testTag)
	for _, primaryPaused := range []bool{false, true} {
		nw := nodeWallet(t, phrases[1])
		a, err := keyactions.AccountOpening(nw, wallet.RegisteredKeys{}, false, primaryPaused, !primaryPaused)
		if err != nil {
			t.Fatal(err)
		}
		a.GasPrice = 25
		want, err := keyactions.Build(nw, a, wallet.RegisteredKeys{}, 4600, account.Account{Address: nw.MainAddress.ByteValue}.ReplyBytes())
		if err != nil {
			t.Fatal(err)
		}
		w, err := core.OpenWallet(testNet(t, primaryPaused), []byte(phrases[1]))
		if err != nil {
			t.Fatal(err)
		}
		defer w.Close()
		got, err := w.Opening(25, 4600, want.TxParam.SendingTime, want.TxParam.Nonce)
		if err != nil {
			t.Fatal(err)
		}
		p1, p2 := w.PublicKeys()
		pub := p1
		if primaryPaused {
			pub = p2
		}
		sameButSignature(t, got, want, pub, primaryPaused)
		c, _ := w.RecoveryCommitment()
		if !bytes.HasSuffix(want.TxData.OptData, c[:]) || len(want.TxData.OptData) != 40 {
			t.Fatalf("the node's opening does not end in the commitment: %x", want.TxData.OptData)
		}
		if !want.IsKeyRegistration() {
			t.Fatal("not a key registration")
		}
	}
}

func TestTransferRefusals(t *testing.T) {
	w, err := core.OpenWallet(testNet(t, false), []byte(phrases[0]))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	var to [20]byte
	copy(to[:], rnd(t, 20))
	for name, c := range map[string]struct {
		to                               [20]byte
		amount, price, height, at, nonce int64
		code                             core.Code
	}{
		"zero recipient":   {[20]byte{}, 1, 10, 5, 1, 1, core.CodeRecipientReserved},
		"self":             {w.Address(), 1, 10, 5, 1, 1, core.CodeRecipientSelf},
		"commit address":   {addr20(common.RecoveryCommitAddress), 1, 10, 5, 1, 1, core.CodeRecipientReserved},
		"staking account":  {addr20(common.GetDelegatedAccountAddress(1)), 1, 10, 5, 1, 1, core.CodeRecipientReserved},
		"zero amount":      {to, 0, 10, 5, 1, 1, core.CodeAmountRange},
		"negative amount":  {to, -5, 10, 5, 1, 1, core.CodeAmountRange},
		"zero price":       {to, 1, 0, 5, 1, 1, core.CodeGasPriceRange},
		"price over max":   {to, 1, 100001, 5, 1, 1, core.CodeGasPriceRange},
		"negative height":  {to, 1, 10, -1, 1, 1, core.CodeTxField},
		"negative nonce":   {to, 1, 10, 5, 1, -1, core.CodeTxField},
		"no time":          {to, 1, 10, 5, 0, 1, core.CodeTxField},
		"amount+fee wraps": {to, 9223372036854775807, 10, 5, 1, 1, core.CodeAmountRange},
	} {
		if _, err := w.Transfer(c.to, c.amount, c.price, c.height, c.at, c.nonce); codeOf(err) != c.code {
			t.Errorf("%s: %v, want %s", name, err, c.code)
		}
	}
	if _, err := w.Opening(0, 5, 1, 1); codeOf(err) != core.CodeGasPriceRange {
		t.Error("opening at price 0:", err)
	}
}

func TestClosedWalletSignsNothing(t *testing.T) {
	w, err := core.OpenWallet(testNet(t, false), []byte(phrases[0]))
	if err != nil {
		t.Fatal(err)
	}
	var to [20]byte
	copy(to[:], rnd(t, 20))
	w.Close()
	if _, err := w.Transfer(to, 1, 10, 5, 1, 1); codeOf(err) != core.CodeWalletClosed {
		t.Fatal(err)
	}
	if _, err := w.Opening(10, 5, 1, 1); codeOf(err) != core.CodeWalletClosed {
		t.Fatal(err)
	}
}
