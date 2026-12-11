package main

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ethcommon "github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/wallet"
)

const testContract = "0x00000000000000000000000000000000000000aa"

// writeKey writes a fresh confirmer key file with the given permissions.
func writeKey(t *testing.T, perm os.FileMode) string {
	t.Helper()
	k, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "confirmer.key")
	if err := os.WriteFile(p, []byte("0x"+hex.EncodeToString(crypto.FromECDSA(k))+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, perm); err != nil {
		t.Fatal(err)
	}
	return p
}

func noEnv(string) string { return "" }

// minimalArgs are the flags with no default.
func minimalArgs(t *testing.T) []string {
	return []string{
		"-eth-rpc", "https://eth.example",
		"-contract", testContract,
		"-confirmer-key", writeKey(t, 0o600),
		"-store", filepath.Join(t.TempDir(), "store.json"),
		"-start-block", "100",
	}
}

func TestConfigDefaults(t *testing.T) {
	c, err := parseConfig(minimalArgs(t), noEnv)
	if err != nil {
		t.Fatal(err)
	}
	if c.Node != "127.0.0.1" {
		t.Errorf("node %q, want 127.0.0.1", c.Node)
	}
	if c.Wallet != 0 {
		t.Errorf("wallet %d, want 0", c.Wallet)
	}
	if c.Poll != 15*time.Second {
		t.Errorf("poll %v, want 15s", c.Poll)
	}
	if c.AcceptMargin != 4*time.Hour {
		t.Errorf("accept-margin %v, want 4h", c.AcceptMargin)
	}
	if c.Confirmations != 6 {
		t.Errorf("confirmations %d, want 6", c.Confirmations)
	}
	if c.DeliveryFee != 100_000_000 {
		t.Errorf("delivery-fee %d, want 1 QWD", c.DeliveryFee)
	}
	if c.GasPrice != 10 {
		t.Errorf("gas-price %d, want 10", c.GasPrice)
	}
	if c.BlockRange != 2000 {
		t.Errorf("block-range %d, want 2000", c.BlockRange)
	}
	if c.StartBlock != 100 {
		t.Errorf("start-block %d, want 100", c.StartBlock)
	}
	if c.Contract != ethcommon.HexToAddress(testContract) {
		t.Errorf("contract %s", c.Contract.Hex())
	}
}

func TestConfigRejectsWorldReadableKey(t *testing.T) {
	for _, perm := range []os.FileMode{0o644, 0o604, 0o640, 0o660, 0o700} {
		args := minimalArgs(t)
		for i := range args {
			if args[i] == "-confirmer-key" {
				args[i+1] = writeKey(t, perm)
			}
		}
		if _, err := parseConfig(args, noEnv); err == nil || !strings.Contains(err.Error(), "0600") {
			t.Errorf("key mode %o accepted (err %v)", perm, err)
		}
	}
}

func TestConfigRejectsMissingKeyFile(t *testing.T) {
	args := append(minimalArgs(t), "-confirmer-key", filepath.Join(t.TempDir(), "nope"))
	if _, err := parseConfig(args, noEnv); err == nil {
		t.Fatal("missing key file accepted")
	}
}

func TestConfigRequired(t *testing.T) {
	for _, flag := range []string{"-eth-rpc", "-contract", "-confirmer-key", "-store", "-start-block"} {
		args := minimalArgs(t)
		var kept []string
		for i := 0; i < len(args); i += 2 {
			if args[i] != flag {
				kept = append(kept, args[i], args[i+1])
			}
		}
		if _, err := parseConfig(kept, noEnv); err == nil || !strings.Contains(err.Error(), strings.TrimPrefix(flag, "-")) {
			t.Errorf("without %s: err %v", flag, err)
		}
	}
}

func TestConfigRejectsBadValues(t *testing.T) {
	cases := [][]string{
		{"-start-block", "0"},
		{"-confirmations", "-1"},
		{"-accept-margin", "-1h"},
		{"-delivery-fee", "-1"},
		{"-gas-price", "0"},
		{"-gas-price", "100001"},
		{"-gas-price", "1.5"},
		// The reserve must cover a delivery's fee at the price (3,000,000,000
		// at 100,000, 30,000 gas).
		{"-gas-price", "100000"},
		{"-gas-price", "100000", "-delivery-fee", "2999999999"},
		{"-poll", "0s"},
		{"-poll", "-5s"},
		{"-wallet", "256"},
		{"-wallet", "-1"},
		{"-contract", "0x1234"},
		{"-contract", "0x0000000000000000000000000000000000000000"},
		{"-block-range", "0"},
	}
	for _, c := range cases {
		args := append(minimalArgs(t), c...)
		if _, err := parseConfig(args, noEnv); err == nil {
			t.Errorf("%v accepted", c)
		}
	}
}

func TestConfigGasPriceWithReserve(t *testing.T) {
	c, err := parseConfig(append(minimalArgs(t), "-gas-price", "100000", "-delivery-fee", "3000000000"), noEnv)
	if err != nil || c.GasPrice != 100000 {
		t.Fatalf("gas price %d, err %v", c.GasPrice, err)
	}
}

func TestConfigRejectsPositionalArgs(t *testing.T) {
	if _, err := parseConfig(append(minimalArgs(t), "extra"), noEnv); err == nil {
		t.Fatal("stray argument accepted")
	}
}

func TestConfigFromEnv(t *testing.T) {
	env := map[string]string{
		"SALEBOT_ETH_RPC":       "https://env.example",
		"SALEBOT_CONTRACT":      testContract,
		"SALEBOT_CONFIRMER_KEY": writeKey(t, 0o400),
		"SALEBOT_STORE":         filepath.Join(t.TempDir(), "s.json"),
		"SALEBOT_START_BLOCK":   "7",
		"SALEBOT_POLL":          "30s",
		"SALEBOT_NODE":          "10.0.0.1",
	}
	c, err := parseConfig([]string{"-node", "10.0.0.2"}, func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if c.EthRPC != "https://env.example" || c.StartBlock != 7 || c.Poll != 30*time.Second {
		t.Errorf("env not applied: %+v", c)
	}
	if c.Node != "10.0.0.2" {
		t.Errorf("flag must win over env, node %q", c.Node)
	}
}

func TestConfigBadEnvValue(t *testing.T) {
	env := map[string]string{"SALEBOT_POLL": "soon"}
	if _, err := parseConfig(minimalArgs(t), func(k string) string { return env[k] }); err == nil {
		t.Fatal("unparseable env value accepted")
	}
}

func TestLoadConfirmerKey(t *testing.T) {
	p := writeKey(t, 0o600)
	k, err := loadConfirmerKey(p)
	if err != nil || k == nil {
		t.Fatalf("key %v, err %v", k, err)
	}
	if _, err := loadConfirmerKey(writeKey(t, 0o644)); err == nil {
		t.Fatal("world-readable key loaded")
	}
	bad := filepath.Join(t.TempDir(), "bad.key")
	if err := os.WriteFile(bad, []byte("not hex"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadConfirmerKey(bad); err == nil {
		t.Fatal("garbage key loaded")
	}
}

func TestConfirmerRefusal(t *testing.T) {
	k, _ := crypto.GenerateKey()
	a := crypto.PubkeyToAddress(k.PublicKey)
	if r := confirmerRefusal(a, a); r != "" {
		t.Errorf("matching confirmer refused: %s", r)
	}
	other, _ := crypto.GenerateKey()
	if r := confirmerRefusal(a, crypto.PubkeyToAddress(other.PublicKey)); r == "" {
		t.Error("mismatched confirmer accepted")
	}
}

func TestHotAccountRefusal(t *testing.T) {
	hot := common.Address{}
	hot.Init(append([]byte{0x42}, make([]byte, 19)...))
	open := wallet.RegisteredKeys{HasPrimary: true, AnyPrimary: true}
	open.SpareCommit.Init(append([]byte{0x07}, make([]byte, 19)...))
	escrow := func(delay int64) []byte {
		return account.Account{Address: hot.ByteValue, Balance: 5, TransactionDelay: delay}.ReplyBytes()
	}

	if r := hotAccountRefusal(hot, escrow(hotEscrowDelay), open); r != "" {
		t.Fatalf("good hot account refused: %s", r)
	}
	cases := map[string]struct {
		acc  []byte
		keys wallet.RegisteredKeys
		want string
	}{
		"missing":       {account.Account{}.ReplyBytes(), open, "does not exist"},
		"other address": {account.Account{Address: [20]byte{9}, TransactionDelay: hotEscrowDelay}.ReplyBytes(), open, "does not exist"},
		"not escrow":    {escrow(0), open, "not an escrow"},
		"short delay":   {escrow(360), open, "720"},
		"long delay":    {escrow(60480), open, "720"},
		"not open":      {escrow(hotEscrowDelay), wallet.RegisteredKeys{HasPrimary: true, AnyPrimary: true}, "spare"},
		"garbage":       {[]byte{1, 2, 3}, open, "unreadable"},
		// Stage 2C: an escrow policy still pending names the block it
		// takes force at (500 + RecoveryCommitMaturityBlocks).
		"pending escrow": {account.Account{Address: hot.ByteValue, Balance: 5, PendingTransactionDelay: hotEscrowDelay,
			PolicyPendingHeight: 500}.ReplyBytes(), open, "takes force at block 60980"},
		// Fix round 1, M1: the kind is named, and a wrong pending delay is
		// said to be refused once in force.
		"pending wrong delay": {account.Account{Address: hot.ByteValue, Balance: 5, PendingTransactionDelay: 8640,
			PolicyPendingHeight: 500}.ReplyBytes(), open, "will be refused"},
		"pending multisig": {account.Account{Address: hot.ByteValue, Balance: 5, PendingMultiSignNumber: 1,
			PendingMultiSignAddresses: [][20]byte{{1}}, PolicyPendingHeight: 500}.ReplyBytes(), open, "multisig"},
	}
	for name, c := range cases {
		r := hotAccountRefusal(hot, c.acc, c.keys)
		if r == "" || !strings.Contains(r, c.want) {
			t.Errorf("%s: refusal %q, want containing %q", name, r, c.want)
		}
	}
}
