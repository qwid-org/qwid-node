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

// sameBody: the node decodes the core's bytes into want, the signature aside,
// which it returns (slot byte first).
func sameBody(t *testing.T, got *core.Tx, want transactionsDefinition.Transaction) []byte {
	t.Helper()
	dec, left, err := (&transactionsDefinition.Transaction{}).GetFromBytes(got.Bytes)
	if err != nil || len(left) != 0 {
		t.Fatalf("the node cannot decode the core's bytes: %v, %d left", err, len(left))
	}
	if !dec.HashMatchesBody() || got.Hash != [32]byte(dec.Hash) {
		t.Fatal("the hash is not the hash of the body")
	}
	if got.Hash != [32]byte(want.Hash) {
		t.Fatalf("hash %x, the node's %x", got.Hash, [32]byte(want.Hash))
	}
	fee, _ := want.CalcFee()
	if got.Gas != want.GasUsage || got.Fee != fee || got.Height != want.Height {
		t.Fatalf("gas %d fee %d height %d, the node's %d %d %d", got.Gas, got.Fee, got.Height, want.GasUsage, fee, want.Height)
	}
	sig := dec.Signature.GetBytes()
	dec.Signature = want.Signature
	if !bytes.Equal(dec.GetBytes(), want.GetBytes()) {
		t.Fatalf("bytes differ from the node's:\ncore %x\nnode %x", dec.GetBytes(), want.GetBytes())
	}
	if !dec.IsKeyRegistration() {
		t.Fatal("the node does not take it for a key registration")
	}
	return sig
}

func nodeBuild(t *testing.T, nw *wallet.Wallet, a keyactions.Action) transactionsDefinition.Transaction {
	t.Helper()
	a.GasPrice = 25
	tx, err := keyactions.Build(nw, a, wallet.RegisteredKeys{}, 4600, account.Account{Address: nw.MainAddress.ByteValue}.ReplyBytes())
	if err != nil {
		t.Fatal(err)
	}
	return tx
}

func TestRegisterSpareParity(t *testing.T) {
	common.SetChainTagForTest(t, testTag)
	for _, c := range []struct {
		slotPrimary, paused bool
	}{{false, false}, {false, true}, {true, true}, {true, false}} {
		nw := nodeWallet(t, phrases[1])
		key, scheme := nw.Account2.PublicKey, common.SigName2()
		if c.slotPrimary {
			key, scheme = nw.Account1.PublicKey, common.SigName()
		}
		want := nodeBuild(t, nw, keyactions.Action{Kind: keyactions.CommittedSpare, Key: key, SignPrimary: c.slotPrimary, Recipient: nw.MainAddress})
		w, err := core.OpenWallet(testNet(t, c.paused), []byte(phrases[1]))
		if err != nil {
			t.Fatal(err)
		}
		defer w.Close()
		got, err := w.RegisterSpare(c.slotPrimary, 25, 4600, want.TxParam.SendingTime, want.TxParam.Nonce)
		if err != nil {
			t.Fatal(err)
		}
		sig := sameBody(t, got, want)
		flag := byte(1)
		if c.slotPrimary {
			flag = 0
		}
		msg, _ := common.SigningMessage(common.KindTx, got.Hash[:])
		if sig[0] != flag || !verifies(t, scheme, key.GetBytes(), msg, sig[1:]) {
			t.Fatalf("slot primary=%v: not signed by the registered key itself in its own slot", c.slotPrimary)
		}
		if len(want.TxData.OptData) != 0 || want.TxData.Recipient != nw.MainAddress || want.TxData.Amount != 0 {
			t.Fatal("not a pure registration to the identity")
		}
		if got.Gas != w.RegistrationGas(false, c.slotPrimary) || got.Gas != int64(30000+100*len(key.WireBytes())) {
			t.Fatal("gas", got.Gas)
		}
	}
}

func TestRegisterVouchedParity(t *testing.T) {
	common.SetChainTagForTest(t, testTag)
	// A new secondary key vouched for by the primary (primary live), and a new
	// primary key vouched for by the secondary (primary paused).
	for _, slotPrimary := range []bool{false, true} {
		nw := nodeWallet(t, phrases[1])
		key, keyScheme := nw.Account2.PublicKey, common.SigName2()
		voucher, voucherScheme := nw.Account1.PublicKey, common.SigName()
		if slotPrimary {
			key, keyScheme, voucher, voucherScheme = voucher, voucherScheme, key, keyScheme
		}
		want := nodeBuild(t, nw, keyactions.Action{Kind: keyactions.Vouched, Key: key, SignPrimary: !slotPrimary, Recipient: common.KeyRegisterAddress})
		w, err := core.OpenWallet(testNet(t, slotPrimary), []byte(phrases[1]))
		if err != nil {
			t.Fatal(err)
		}
		defer w.Close()
		got, err := w.RegisterVouched(slotPrimary, 25, 4600, want.TxParam.SendingTime, want.TxParam.Nonce)
		if err != nil {
			t.Fatal(err)
		}
		// The proof of possession is a randomized signature: take the core's
		// into the node's transaction, then everything else must be equal.
		dec, _, err := (&transactionsDefinition.Transaction{}).GetFromBytes(got.Bytes)
		if err != nil {
			t.Fatal(err)
		}
		proof := dec.TxData.OptData
		if len(proof) != len(want.TxData.OptData) {
			t.Fatalf("proof of %d bytes, the node's has %d", len(proof), len(want.TxData.OptData))
		}
		want.TxData.OptData = proof
		if err := want.CalcHashAndSet(); err != nil {
			t.Fatal(err)
		}
		sig := sameBody(t, got, want)
		if !dec.IsVouchedRegistration() || want.TxData.Recipient != common.KeyRegisterAddress {
			t.Fatal("not a vouched registration")
		}
		keyFlag, voucherFlag := byte(1), byte(0)
		if slotPrimary {
			keyFlag, voucherFlag = 0, 1
		}
		keyID, _ := common.KeyID(keyScheme, key.GetBytes())
		pop, _ := common.KeyPossessionMessage(nw.MainAddress, keyID)
		if proof[0] != keyFlag || !verifies(t, keyScheme, key.GetBytes(), pop, proof[1:]) {
			t.Fatal("the proof is not the new key's signature over the possession message")
		}
		msg, _ := common.SigningMessage(common.KindTx, got.Hash[:])
		if sig[0] != voucherFlag || !verifies(t, voucherScheme, voucher.GetBytes(), msg, sig[1:]) {
			t.Fatal("not signed by the key of the other slot")
		}
		if got.Gas != w.RegistrationGas(true, slotPrimary) || got.Gas != int64(30000+100*(len(proof)+len(key.WireBytes()))) {
			t.Fatal("gas", got.Gas)
		}
	}
}

func TestRegistrationsAfterReplacement(t *testing.T) {
	common.SetChainTagForTest(t, testTag)
	// Primary replaced while paused: the new primary key, vouched for by the
	// (unchanged) secondary.
	w, err := core.OpenIdentity(netOf(t, newPrimary, common.SigName2(), true), []byte(phrases[0]), common.SigName(), common.SigName2())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	got, err := w.RegisterVouched(true, 10, 50, 9, 3)
	if err != nil {
		t.Fatal(err)
	}
	dec, _, err := (&transactionsDefinition.Transaction{}).GetFromBytes(got.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	pub, id := nodeKey(t, phrases[0], newPrimary, true)
	if !bytes.Equal(dec.TxData.Pubkey.GetBytes(), pub) {
		t.Fatal("the enclosed key is not the phrase's key of the new scheme")
	}
	identity := common.Address{ByteValue: w.Address()}
	pop, _ := common.KeyPossessionMessage(identity, common.Address{ByteValue: id})
	proof := dec.TxData.OptData
	if proof[0] != 0 || !verifies(t, newPrimary, pub, pop, proof[1:]) {
		t.Fatal("proof")
	}
	spub, _ := nodeKey(t, phrases[0], common.SigName2(), false)
	msg, _ := common.SigningMessage(common.KindTx, got.Hash[:])
	sig := dec.Signature.GetBytes()
	if sig[0] != 1 || !verifies(t, common.SigName2(), spub, msg, sig[1:]) {
		t.Fatal("voucher")
	}
	if dec.TxParam.Sender.ByteValue != identity.ByteValue {
		t.Fatal("sender")
	}
	// The committed spare of a replaced slot cannot register: the node takes
	// no key of a replaced scheme.
	w2, _ := core.OpenIdentity(netOf(t, common.SigName(), newSecondary, false), []byte(phrases[0]), common.SigName(), common.SigName2())
	defer w2.Close()
	if _, err := w2.RegisterSpare(false, 10, 50, 9, 3); codeOf(err) != core.CodeSchemeReplaced {
		t.Fatalf("spare of a replaced scheme: %v", err)
	}
	// ...but its new key registers, vouched for by the primary.
	if _, err := w2.RegisterVouched(false, 10, 50, 9, 3); err != nil {
		t.Fatal(err)
	}
}
