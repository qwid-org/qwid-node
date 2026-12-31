package qwidmobile

import (
	"bytes"
	"encoding/hex"
	"os"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/internal/testhome"
	"github.com/qwid-org/qwid-node/mobile/core"
)

func TestMain(m *testing.M) { os.Exit(testhome.Run(m)) }

const phrase = "legal winner thank year wave sausage worth useful legal winner thank year wave sausage worth useful legal winner thank year wave sausage worth title"

func fixture(t *testing.T) (*Network, *Wallet, core.Vectors) {
	t.Helper()
	v, err := core.EmbeddedVectors()
	if err != nil {
		t.Fatal(err)
	}
	n, err := NewNetwork(v.ChainTag, v.ChainID, v.Primary, v.Secondary, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	w, err := OpenWallet(n, []byte(v.Wallets[1].Phrase))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	return n, w, v
}

func TestBindEqualsVectors(t *testing.T) {
	n, w, v := fixture(t)
	x := v.Wallets[1]
	if w.Address() != x.Address || w.KeyIDs() != x.PrimaryKey+","+x.SecondaryKey {
		t.Fatal("address or key ids differ from the vectors")
	}
	tx, err := w.BuildTransfer(x.Transfer.To, x.Transfer.Amount, x.Transfer.GasPrice, x.Transfer.Height, x.Transfer.SendingTime, x.Transfer.Nonce)
	if err != nil || tx.TxHash() != x.Transfer.Hash || tx.Fee() != x.Transfer.Fee || tx.Gas() != x.Transfer.Gas || tx.Height() != x.Transfer.Height {
		t.Fatal("transfer differs from the vectors", err)
	}
	if !bytes.Contains(tx.Bytes(), mustHex(t, x.Transfer.Hash)) {
		t.Fatal("the bytes do not carry the hash")
	}
	if TransferFee(x.Transfer.GasPrice) != x.Transfer.Fee {
		t.Fatal("TransferFee")
	}
	op, err := w.BuildOpening(x.Opening.GasPrice, x.Opening.Height, x.Opening.SendingTime, x.Opening.Nonce)
	if err != nil || op.TxHash() != x.Opening.Hash || w.OpeningFee(x.Opening.GasPrice) != x.Opening.Fee {
		t.Fatal("opening differs from the vectors", err)
	}
	bare, err := w.BuildOpeningWithoutRecovery(x.Opening.GasPrice, x.Opening.Height, x.Opening.SendingTime, x.Opening.Nonce)
	if err != nil || bare.TxHash() == op.TxHash() || bare.Fee() != op.Fee()-2000*x.Opening.GasPrice {
		t.Fatal("the opening without a recovery commitment", err)
	}
	for _, s := range []struct {
		v     core.VectorTx
		build func(account int, amount, gasPrice, height, sendingTime, nonce int64) (*SignedTx, error)
	}{{x.Stake, w.BuildStake}, {x.Unstake, w.BuildUnstake}, {x.Withdraw, w.BuildWithdraw}} {
		tx, err := s.build(s.v.Account, s.v.Amount, s.v.GasPrice, s.v.Height, s.v.SendingTime, s.v.Nonce)
		if err != nil || tx.TxHash() != s.v.Hash || tx.Fee() != TransferFee(s.v.GasPrice) || tx.Fee() != s.v.Fee {
			t.Fatal("a staking transaction differs from the vectors", err)
		}
	}
	if _, err := w.BuildStake(0, 5, 10, 5, 1, 1); err == nil || !strings.HasPrefix(err.Error(), "stake_account_range:") {
		t.Fatal("stake into account 0:", err)
	}
	d, c := x.Deploy, x.Call
	dep, err := w.BuildDeploy(d.Data, d.Amount, d.Gas, d.GasPrice, d.Height, d.SendingTime, d.Nonce)
	least, _ := ContractMinGas(true, d.Data)
	if err != nil || dep.TxHash() != d.Hash || dep.Fee() != d.Fee || least != d.Gas {
		t.Fatal("the deployment differs from the vectors", err)
	}
	cl, err := w.BuildContractCall(c.To, c.Data, c.Amount, c.Gas, c.GasPrice, c.Height, c.SendingTime, c.Nonce)
	estimate, _ := ContractGasEstimate(false, c.Data)
	if err != nil || cl.TxHash() != c.Hash || cl.Fee() != c.Fee || estimate != c.Gas {
		t.Fatal("the contract call differs from the vectors", err)
	}
	if _, err := w.BuildContractCall("nothex", "01", 0, ContractMaxGas(), 10, 5, 1, 1); err == nil || !strings.HasPrefix(err.Error(), "recipient_format:") {
		t.Fatal("a call of no address:", err)
	}
	if _, err := w.BuildDeploy("0x01", 0, ContractMaxGas(), 10, 5, 1, 1); err == nil || !strings.HasPrefix(err.Error(), "contract_data:") {
		t.Fatal("a deployment of no hex:", err)
	}
	r := x.RegisterSpare
	sp, err := w.BuildRegisterSpare(false, r.GasPrice, r.Height, r.SendingTime, r.Nonce)
	if err != nil || sp.TxHash() != r.Hash || sp.Fee() != r.Fee || w.RegistrationFee(false, false, r.GasPrice) != r.Fee {
		t.Fatal("the spare registration differs from the vectors", err)
	}
	r = x.RegisterVouched
	vo, err := w.BuildRegisterVouched(false, r.GasPrice, r.Height, r.SendingTime, r.Nonce)
	if err != nil || vo.Fee() != r.Fee || w.RegistrationFee(true, false, r.GasPrice) != r.Fee {
		t.Fatal("the vouched registration differs from the vectors", err)
	}
	if f, err := n.RegistrationFee("", "", true, false, r.GasPrice); err != nil || f != r.Fee {
		t.Fatal("Network.RegistrationFee", f, err)
	}
	if f, err := n.RegistrationFee(v.Primary, v.Secondary, false, false, x.RegisterSpare.GasPrice); err != nil || f != x.RegisterSpare.Fee {
		t.Fatal("Network.RegistrationFee, spare", f, err)
	}
	if w.CurrentKeyIDs() != w.KeyIDs() || w.IdentitySchemes() != v.Primary+","+v.Secondary {
		t.Fatal("current keys or identity schemes", w.CurrentKeyIDs(), w.IdentitySchemes())
	}
	// The identity survives a replaced primary scheme, and is found again
	// from its key ids alone.
	n2, err := NewNetwork(v.ChainTag, v.ChainID, "ML-DSA-44", v.Secondary, true, 0)
	if err != nil {
		t.Fatal(err)
	}
	w2, err := OpenIdentity(n2, []byte(x.Phrase), v.Primary, v.Secondary)
	if err != nil {
		t.Fatal(err)
	}
	defer w2.Close()
	if w2.Address() != x.Address || w2.KeyIDs() != w.KeyIDs() || w2.CurrentKeyIDs() == w.KeyIDs() {
		t.Fatal("identity across a replacement")
	}
	if _, err := w2.BuildRegisterVouched(true, 10, 5, 1, 1); err != nil {
		t.Fatal(err)
	}
	if got, err := FindIdentitySchemes([]byte(x.Phrase), x.PrimaryKey, x.SecondaryKey); err != nil || got != v.Primary+","+v.Secondary {
		t.Fatal(got, err)
	}
	if _, err := FindIdentitySchemes([]byte(x.Phrase), x.SecondaryKey, x.PrimaryKey); err == nil || !strings.HasPrefix(err.Error(), "wallet_mismatch:") {
		t.Fatal("foreign ids:", err)
	}
	if n.MaxGasPrice() != core.DefaultMaxGasPrice {
		t.Fatal("max gas price default")
	}
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Every error crossing the boundary starts with its code and a colon.
func TestErrorsCarryCodes(t *testing.T) {
	_, w, v := fixture(t)
	x := v.Wallets[1].Transfer
	code := func(err error) string {
		if err == nil {
			return ""
		}
		c, _, ok := strings.Cut(err.Error(), ": ")
		if !ok {
			t.Errorf("no code in %q", err)
		}
		return c
	}
	n2, err := NewNetwork("zz", 23, "a", "b", false, 0)
	if n2 != nil || code(err) != "network_invalid" {
		t.Error(err)
	}
	if _, err := OpenWallet(nil, []byte(phrase)); code(err) != "network_invalid" {
		t.Error(err)
	}
	for want, p := range map[string]string{
		"phrase_word_count":   "legal winner",
		"phrase_unknown_word": strings.Replace(phrase, "sausage", "sosage", 1),
		"phrase_checksum":     strings.TrimSuffix(phrase, "title") + "zoo",
	} {
		if err := CheckPhrase([]byte(p)); code(err) != want {
			t.Errorf("%s: %v", want, err)
		}
	}
	if err := CheckPhrase([]byte(strings.ToUpper(phrase))); err != nil {
		t.Error(err)
	}
	if _, err := w.BuildTransfer("nothex", 1, 10, 1, 1, 1); code(err) != "recipient_format" {
		t.Error(err)
	}
	if _, err := w.BuildTransfer(w.Address(), 1, 10, 1, 1, 1); code(err) != "recipient_self" {
		t.Error(err)
	}
	if _, err := w.BuildTransfer(strings.Repeat("0", 40), 1, 10, 1, 1, 1); code(err) != "recipient_reserved" {
		t.Error(err)
	}
	if _, err := w.BuildTransfer(x.To, 0, 10, 1, 1, 1); code(err) != "amount_range" {
		t.Error(err)
	}
	if _, err := w.BuildTransfer(x.To, 1, 0, 1, 1, 1); code(err) != "gas_price_range" {
		t.Error(err)
	}
	if _, err := w.BuildTransfer(x.To, 1, 10, -1, 1, 1); code(err) != "tx_field" {
		t.Error(err)
	}
	if _, err := ParseAmount("1,5"); code(err) != "amount_format" {
		t.Error(err)
	}
	if _, err := ParseAmount("99999999999999999999"); code(err) != "amount_range" {
		t.Error(err)
	}
	toText, err := AddressText(x.To)
	if err != nil {
		t.Fatal(err)
	}
	if hexBack, err := ParseAddress(" " + toText + "\n"); err != nil || hexBack != x.To {
		t.Errorf("ParseAddress(%q) = %q, %v", toText, hexBack, err)
	}
	kid, err := KeyIdText(x.To)
	if err != nil || len(kid) != 45 {
		t.Errorf("KeyIdText: %q, %v", kid, err)
	}
	for in, want := range map[string]string{
		toText: "", "0x" + x.To: "", w.AddressText(): "recipient_self", "xyz": "recipient_format",
		x.To: "address_bare_hex", kid: "address_key_id", toText[:41] + "q" + "": "",
	} {
		if in == toText[:41]+"q" {
			if in == toText {
				continue
			}
			want = "address_checksum"
		}
		if got := ValidRecipient(in, w.Address()); got != want {
			t.Errorf("ValidRecipient(%q) = %q, want %q", in, got, want)
		}
	}
	if _, err := ParseAddress(x.To); code(err) != "address_bare_hex" {
		t.Errorf("ParseAddress of bare hex: %v", err)
	}
	w.Close()
	if _, err := w.BuildTransfer(x.To, 1, 10, 1, 1, 1); code(err) != "wallet_closed" {
		t.Error(err)
	}
	if _, err := w.BuildOpening(10, 1, 1, 1); code(err) != "wallet_closed" {
		t.Error(err)
	}
}

func TestSelfTest(t *testing.T) {
	if err := SelfTest(); err != nil {
		t.Fatal(err)
	}
	if FormatAmount(150000000) != "1.5" {
		t.Fatal("FormatAmount")
	}
}

func TestSetHome(t *testing.T) {
	for _, name := range []string{"HOME", "USERPROFILE"} {
		t.Setenv(name, os.Getenv(name)) // restored at the end
	}
	dir := t.TempDir() + "/app/Library/Application Support"
	if err := SetHome(dir); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("HOME") != dir {
		t.Fatal("HOME not set")
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		t.Fatal("home directory not made")
	}
	if err := SetHome(""); err == nil || !strings.HasPrefix(err.Error(), "internal: ") {
		t.Fatalf("empty home: %v", err)
	}
}
