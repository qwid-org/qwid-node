package main

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// S10-03: the load tool spends the node wallet's funds. It needs an explicit
// recipient, a finite count and a typed testnet acknowledgement.
func TestParseLoadArgs(t *testing.T) {
	const bare = "265b58a9f02dd71108e3a81e9312bb982db84426"
	to := "0x" + bare
	// The recipient is a wallet input: the text form names the same bytes
	// as 0x and hex, and bare hex (no checksum) is refused.
	if _, err := parseLoadArgs([]string{"-testnet", "-to", bare}); err == nil {
		t.Fatal("a bare hex recipient was accepted")
	}
	parsed, perr := common.ParseAddressInput(to)
	if perr != nil {
		t.Fatal(perr)
	}
	if cfg, err := parseLoadArgs([]string{"-testnet", "-to", common.AddressText(parsed)}); err != nil || cfg.recipient.ByteValue != parsed {
		t.Fatalf("the text form: %v, recipient %x", err, cfg.recipient.ByteValue)
	}
	if _, err := parseLoadArgs([]string{"-to", to, "-count", "5"}); err == nil {
		t.Fatal("ran without the testnet acknowledgement")
	}
	if _, err := parseLoadArgs([]string{"-testnet"}); err == nil {
		t.Fatal("ran without a recipient")
	}
	if _, err := parseLoadArgs([]string{"-testnet", "-to", "zz"}); err == nil {
		t.Fatal("accepted a malformed recipient")
	}
	if _, err := parseLoadArgs([]string{"-testnet", "-to", to, "-count", "0"}); err == nil {
		t.Fatal("accepted an unbounded run")
	}
	cfg, err := parseLoadArgs([]string{"-testnet", "-to", to, "-count", "7", "-workers", "2", "-node", "10.0.0.5"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.count != 7 || cfg.workers != 2 || cfg.node != "10.0.0.5" || cfg.recipient.GetHex() != bare || cfg.gasPrice != 10 {
		t.Fatalf("cfg = %+v", cfg)
	}
	// COORD-04: -gas-price goes through keyactions.GasPrice.
	if cfg, err := parseLoadArgs([]string{"-testnet", "-to", to, "-gas-price", "500"}); err != nil || cfg.gasPrice != 500 {
		t.Fatalf("-gas-price 500: %+v %v", cfg, err)
	}
	if _, err := parseLoadArgs([]string{"-testnet", "-to", to, "-gas-price", "0"}); err == nil {
		t.Fatal("accepted gas price 0")
	}
}
