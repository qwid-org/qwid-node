package main

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// qwd is one QWD in base units.
const qwd int64 = 100_000_000

// A recipient written as text, with its checksum (the CLI takes what a person types).
func someAddress(t *testing.T, b byte) (common.Address, string) {
	t.Helper()
	raw := [20]byte{}
	for i := range raw {
		raw[i] = b
	}
	a, err := common.BytesToAddress(raw[:])
	if err != nil {
		t.Fatal(err)
	}
	return a, common.AddressText(raw)
}

func TestParseArgsRefusesBadInput(t *testing.T) {
	_, to := someAddress(t, 7)
	hash := strings.Repeat("ab", 32)
	cases := map[string][]string{
		"no command":            {},
		"unknown command":       {"burn", "-amount", "1"},
		"send without -to":      {"send", "-amount", "1"},
		"send without -amount":  {"send", "-to", to},
		"send of zero":          {"send", "-to", to, "-amount", "0"},
		"exponent amount":       {"send", "-to", to, "-amount", "1e3"},
		"negative amount":       {"send", "-to", to, "-amount", "-5"},
		"nine decimals":         {"send", "-to", to, "-amount", "0.000000001"},
		"bare hex recipient":    {"send", "-to", strings.Repeat("07", 20), "-amount", "1"},
		"wallet out of range":   {"send", "-wallet", "256", "-to", to, "-amount", "1"},
		"gas price zero":        {"send", "-gas-price", "0", "-to", to, "-amount", "1"},
		"stake account 0":       {"stake", "-account", "0", "-amount", "1000"},
		"stake account 256":     {"stake", "-account", "256", "-amount", "1000"},
		"stake without account": {"stake", "-amount", "1000"},
		"withdraw account 0":    {"withdraw", "-account", "0", "-amount", "1"},
		"approve short hash":    {"approve", "-tx", "abcd", "-to", to},
		"approve without -to":   {"approve", "-tx", hash},
		"operator on unstake":   {"unstake", "-account", "1", "-amount", "1", "-operator"},
		"stray argument":        {"send", "-to", to, "-amount", "1", "extra"},
	}
	for name, args := range cases {
		if _, err := parseArgs(args); err == nil {
			t.Errorf("%s: %q accepted", name, args)
		}
	}
}

func TestParseArgsReadsEachCommand(t *testing.T) {
	want, to := someAddress(t, 7)
	r, err := parseArgs([]string{"send", "-wallet", "4", "-node", "10.0.0.2", "-gas-price", "25", "-yes", "-to", to, "-amount", "12.5"})
	if err != nil {
		t.Fatal(err)
	}
	if r.cmd != "send" || r.wallet != 4 || r.node != "10.0.0.2" || r.gasPrice != 25 || !r.yes || r.to != want || r.amount != 1_250_000_000 {
		t.Fatalf("send parsed as %+v", r)
	}
	r, err = parseArgs([]string{"send", "-to", "0x" + strings.Repeat("07", 20), "-amount", "1"})
	if err != nil || r.to != want || r.wallet != 0 || r.node != "127.0.0.1" || r.gasPrice != 10 || r.yes {
		t.Fatalf("0x recipient and defaults: %+v, %v", r, err)
	}
	r, err = parseArgs([]string{"stake", "-account", "2", "-amount", "1000", "-operator"})
	if err != nil || r.account != 2 || r.amount != 1000*qwd || !r.operator {
		t.Fatalf("stake: %+v, %v", r, err)
	}
	r, err = parseArgs([]string{"balance", "-wallet", "3"})
	if err != nil || r.cmd != "balance" || r.wallet != 3 {
		t.Fatalf("balance: %+v, %v", r, err)
	}
	hash := strings.Repeat("ab", 32)
	r, err = parseArgs([]string{"approve", "-tx", hash, "-to", to})
	if err != nil || r.msigTx.GetHex() != hash || r.to != want {
		t.Fatalf("approve: %+v, %v", r, err)
	}
}

func TestBuildTransfer(t *testing.T) {
	sender, _ := someAddress(t, 1)
	to, text := someAddress(t, 7)
	r, err := parseArgs([]string{"send", "-to", text, "-amount", "3", "-gas-price", "20"})
	if err != nil {
		t.Fatal(err)
	}
	tx, err := buildTx(r, sender)
	if err != nil {
		t.Fatal(err)
	}
	d := tx.TxData
	if d.Recipient != to || d.Amount != 3*qwd || d.LockedAmount != 0 || len(d.OptData) != 0 ||
		len(d.Pubkey.GetBytes()) != 0 || tx.TxParam.Sender != sender || tx.GasPrice != 20 {
		t.Fatalf("transfer built as %+v", tx)
	}
	if tx.TxParam.ChainID != common.GetChainID() {
		t.Fatalf("chain ID %d, want the process's %d", tx.TxParam.ChainID, common.GetChainID())
	}
}

func TestBuildRefusesATransferToADelegatedAccount(t *testing.T) {
	sender, _ := someAddress(t, 1)
	d := common.GetDelegatedAccountAddress(2)
	r, err := parseArgs([]string{"send", "-to", "0x" + hexOf(d), "-amount", "1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := buildTx(r, sender); err == nil || !strings.Contains(err.Error(), "stake") {
		t.Fatalf("transfer to delegated account 2: %v, want a refusal naming stake", err)
	}
}

func TestBuildStakingOperations(t *testing.T) {
	sender, _ := someAddress(t, 1)
	for _, c := range []struct {
		args      []string
		recipient int16
		amount    int64
		opt       []byte
	}{
		{[]string{"stake", "-account", "2", "-amount", "1000"}, 2, 1000 * qwd, nil},
		{[]string{"stake", "-account", "2", "-amount", "1000", "-operator"}, 2, 1000 * qwd, []byte{1}},
		{[]string{"unstake", "-account", "5", "-amount", "7"}, 5, -7 * qwd, nil},
		{[]string{"withdraw", "-account", "5", "-amount", "0.5"}, 256 + 5, -50_000_000, nil},
	} {
		r, err := parseArgs(c.args)
		if err != nil {
			t.Fatalf("%q: %v", c.args, err)
		}
		tx, err := buildTx(r, sender)
		if err != nil {
			t.Fatalf("%q: %v", c.args, err)
		}
		d := tx.TxData
		if d.Recipient != common.GetDelegatedAccountAddress(c.recipient) || d.Amount != c.amount ||
			string(d.OptData) != string(c.opt) || d.LockedAmount != 0 || d.ReleasePerBlock != 0 {
			t.Errorf("%q built as recipient %s amount %d opt %x lock %d", c.args, d.Recipient.GetHex(), d.Amount, d.OptData, d.LockedAmount)
		}
	}
}

func TestBuildMultisigApproval(t *testing.T) {
	signer, _ := someAddress(t, 1)
	to, text := someAddress(t, 7)
	hash := strings.Repeat("cd", 32)
	r, err := parseArgs([]string{"approve", "-tx", hash, "-to", text})
	if err != nil {
		t.Fatal(err)
	}
	tx, err := buildTx(r, signer)
	if err != nil {
		t.Fatal(err)
	}
	if tx.TxParam.MultiSignTx.GetHex() != hash || tx.TxData.Recipient != to || tx.TxData.Amount != 0 ||
		tx.TxData.LockedAmount != 0 || len(tx.TxData.OptData) != 0 || tx.TxParam.Sender != signer {
		t.Fatalf("approval built as %+v", tx)
	}
	// An approval naming a delegated account is a staking transaction, which
	// carries no multisig hash (RF-1): refused before anything is signed.
	d := common.GetDelegatedAccountAddress(1)
	r, err = parseArgs([]string{"approve", "-tx", hash, "-to", "0x" + hexOf(d)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := buildTx(r, signer); err == nil {
		t.Fatal("approval naming delegated account 1 accepted")
	}
}

func hexOf(a common.Address) string { return a.GetHex() }

func TestParseArgsReadsRegister(t *testing.T) {
	r, err := parseArgs([]string{"register", "-wallet", "0", "-gas-price", "15"})
	if err != nil || r.cmd != "register" || r.wallet != 0 || r.gasPrice != 15 {
		t.Fatalf("register parsed as %+v, %v", r, err)
	}
	if _, err := parseArgs([]string{"register", "-amount", "1"}); err == nil {
		t.Fatal("register with -amount accepted")
	}
}
