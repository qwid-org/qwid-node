package main

import (
	"bytes"
	"crypto/ecdsa"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	ethcommon "github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/cmd/saleBot/qwid"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/keyactions"
	"github.com/qwid-org/qwid-node/wallet"
)

// hotEscrowDelay is the escrow delay, in QWID blocks, the hot sale account
// must have: 2 hours at 10 s per block. It is what makes a stolen hot key
// survivable (every transfer waits two hours, the watchdog alerts and the
// Foundation cancels) and what the delivery's hold fee is computed for.
const hotEscrowDelay = qwid.EscrowDelayBlocks

// config is the bot's command line. Every flag can also be set through the
// environment as SALEBOT_<NAME> (upper case, '-' -> '_'); a flag on the command
// line wins over the environment.
type config struct {
	WitnessRPC, DeploymentFile string
	EthRPC                     string
	Contract                   ethcommon.Address
	ConfirmerKey               string // path of the confirmer's hex private key, mode 0600 or 0400
	Node                       string // QWID node IP (wallet RPC, port 19009)
	Wallet                     uint8  // QWID wallet number of the hot sale account
	Store                      string
	Poll                       time.Duration
	AcceptMargin               time.Duration
	Confirmations              int64
	DeliveryFee                int64 // base units reserved per outstanding delivery
	GasPrice                   int64 // least gas price a delivery is signed at
	StartBlock                 uint64
	BlockRange                 uint64
}

func envName(flagName string) string {
	return "SALEBOT_" + strings.ToUpper(strings.ReplaceAll(flagName, "-", "_"))
}

// parseConfig reads args (without the program name) over the environment
// read through getenv, and validates the result.
func parseConfig(args []string, getenv func(string) string) (config, error) {
	var (
		c         config
		contract  string
		walletNum int
		gasPrice  string
	)
	fs := flag.NewFlagSet("saleBot", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&c.WitnessRPC, "eth-witness-rpc", "", "independent Ethereum RPC for finalized delivery checks")
	fs.StringVar(&c.DeploymentFile, "deployment", "", "approved campaign deployment JSON with measured delivery budget")
	fs.StringVar(&c.EthRPC, "eth-rpc", "", "Ethereum JSON-RPC URL (required)")
	fs.StringVar(&contract, "contract", "", "QwidSale contract address (required)")
	fs.StringVar(&c.ConfirmerKey, "confirmer-key", "", "file with the confirmer's hex private key, mode 0600 (required)")
	fs.StringVar(&c.Node, "node", "127.0.0.1", "QWID node IP (its wallet RPC)")
	fs.IntVar(&walletNum, "wallet", 0, "QWID wallet number of the hot sale account")
	fs.StringVar(&c.Store, "store", "", "sale store file (required; never lose it)")
	fs.DurationVar(&c.Poll, "poll", 15*time.Second, "time between passes")
	fs.DurationVar(&c.AcceptMargin, "accept-margin", 4*time.Hour, "accept only while the buyer's refund is at least this far away")
	fs.Int64Var(&c.Confirmations, "confirmations", 6, "QWID blocks after a delivery settled before confirm()")
	fs.Int64Var(&c.DeliveryFee, "delivery-fee", 100_000_000, "base units reserved per outstanding delivery for its fees")
	fs.StringVar(&gasPrice, "gas-price", "", "least gas price a delivery is signed at, 1..100000 (default 10)")
	fs.Uint64Var(&c.StartBlock, "start-block", 0, "first Ethereum block scanned: the contract's deployment block (required)")
	fs.Uint64Var(&c.BlockRange, "block-range", 2000, "most Ethereum blocks per log query")

	var envErr error
	fs.VisitAll(func(f *flag.Flag) {
		v := getenv(envName(f.Name))
		if v == "" || envErr != nil {
			return
		}
		if err := fs.Set(f.Name, v); err != nil {
			envErr = fmt.Errorf("%s=%q: %v", envName(f.Name), v, err)
		}
	})
	if envErr != nil {
		return config{}, envErr
	}
	if err := fs.Parse(args); err != nil {
		return config{}, err
	}
	if fs.NArg() != 0 {
		return config{}, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}

	var missing []string
	for _, f := range []struct{ name, v string }{
		{"eth-rpc", c.EthRPC}, {"contract", contract}, {"confirmer-key", c.ConfirmerKey}, {"store", c.Store},
	} {
		if f.v == "" {
			missing = append(missing, "-"+f.name)
		}
	}
	if c.StartBlock == 0 {
		missing = append(missing, "-start-block")
	}
	if len(missing) > 0 {
		return config{}, fmt.Errorf("required: %s", strings.Join(missing, ", "))
	}
	if !ethcommon.IsHexAddress(contract) {
		return config{}, fmt.Errorf("-contract %q is not an Ethereum address", contract)
	}
	c.Contract = ethcommon.HexToAddress(contract)
	if c.Contract == (ethcommon.Address{}) {
		return config{}, errors.New("-contract is the zero address")
	}
	if walletNum < 0 || walletNum > 255 {
		return config{}, fmt.Errorf("-wallet %d out of range 0..255", walletNum)
	}
	c.Wallet = uint8(walletNum)
	if c.Poll <= 0 {
		return config{}, fmt.Errorf("-poll must be positive, got %v", c.Poll)
	}
	// Zero means the engine default; negatives would turn its checks around.
	if c.AcceptMargin < 0 {
		return config{}, fmt.Errorf("-accept-margin must not be negative, got %v", c.AcceptMargin)
	}
	if c.Confirmations < 0 {
		return config{}, fmt.Errorf("-confirmations must not be negative, got %d", c.Confirmations)
	}
	if c.DeliveryFee < 0 {
		return config{}, fmt.Errorf("-delivery-fee must not be negative, got %d", c.DeliveryFee)
	}
	var err error
	if c.GasPrice, err = keyactions.GasPrice(gasPrice); err != nil {
		return config{}, fmt.Errorf("-gas-price: %v", err)
	}
	// The balance check reserves -delivery-fee per delivery: it must cover a
	// delivery's fee at this price.
	fee, err := qwid.DeliveryFeeAt(c.GasPrice)
	if err != nil {
		return config{}, fmt.Errorf("-gas-price %d: %v", c.GasPrice, err)
	}
	if c.DeliveryFee < fee {
		return config{}, fmt.Errorf("-delivery-fee %d is below a delivery's fee at -gas-price %d (%d base units)", c.DeliveryFee, c.GasPrice, fee)
	}
	if c.BlockRange == 0 {
		return config{}, errors.New("-block-range must be positive")
	}
	if err := checkKeyFileMode(c.ConfirmerKey); err != nil {
		return config{}, err
	}
	return c, nil
}

// checkKeyFileMode refuses a key file anyone but its owner can read or write
// (mode 0600 or 0400 only).
func checkKeyFileMode(path string) error {
	fi, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("key file: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("key file %s is not a regular file", path)
	}
	if fi.Mode().Perm()&0o177 != 0 {
		return fmt.Errorf("key file %s has mode %04o; it must be 0600 (chmod 600)", path, fi.Mode().Perm())
	}
	return nil
}

// loadConfirmerKey reads the confirmer's secp256k1 private key: hex, with or
// without 0x, surrounding whitespace ignored.
func loadConfirmerKey(path string) (*ecdsa.PrivateKey, error) {
	if err := checkKeyFileMode(path); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	h := strings.TrimPrefix(string(bytes.TrimSpace(raw)), "0x")
	k, err := crypto.HexToECDSA(h)
	if err != nil {
		return nil, fmt.Errorf("key file %s: %w", path, err)
	}
	return k, nil
}

// confirmerRefusal is non-empty when the key the bot signs with is not the
// contract's confirmer: every accept/confirm/reject would revert.
func confirmerRefusal(ours, onChain ethcommon.Address) string {
	if ours != onChain {
		return fmt.Sprintf("the confirmer key is %s but the contract's confirmer() is %s", ours.Hex(), onChain.Hex())
	}
	return ""
}

// hotAccountRefusal is non-empty unless the hot sale account (its DETS
// account bytes and PUBA keys) exists, is an escrow account with exactly
// hotEscrowDelay IN FORCE, and is open: a plain transfer from it passes the
// spare rule. A policy still pending (stage 2C) is refused with the block it
// takes force at.
func hotAccountRefusal(hot common.Address, accBytes []byte, keys wallet.RegisteredKeys) string {
	var acc account.Account
	if err := acc.ReadReply(accBytes); err != nil {
		return fmt.Sprintf("hot account %s: node reply unreadable: %v", common.AddressForCopy(hot.ByteValue), err)
	}
	if !bytes.Equal(acc.Address[:], hot.GetBytes()) {
		return fmt.Sprintf("hot account %s does not exist on the node (fund it first)", common.AddressForCopy(hot.ByteValue))
	}
	if acc.TransactionDelay == 0 && acc.HasPendingPolicy() {
		// Stage 2C: a policy takes force a week after its transaction; the
		// bot needs the delay in force (every delivery is held for it).
		at := account.PolicyTakesForceAt(acc)
		switch {
		case acc.PendingTransactionDelay == 0:
			return fmt.Sprintf("hot account %s has a multisig policy (%d of %d) pending, taking force at block %d: "+
				"the bot needs an escrow account with delay %d blocks, which this account can then never become",
				common.AddressForCopy(hot.ByteValue), acc.PendingMultiSignNumber, len(acc.PendingMultiSignAddresses), at, hotEscrowDelay)
		case acc.PendingTransactionDelay != hotEscrowDelay:
			return fmt.Sprintf("hot account %s has an escrow delay of %d blocks pending, taking force at block %d; "+
				"it will be refused once in force: the delay must be exactly %d (send a policy with %d now; it replaces the pending one and restarts the week)",
				common.AddressForCopy(hot.ByteValue), acc.PendingTransactionDelay, at, hotEscrowDelay, hotEscrowDelay)
		}
		return fmt.Sprintf("hot account %s has its escrow delay of %d blocks still pending: it takes force at block %d; start the bot from then",
			common.AddressForCopy(hot.ByteValue), acc.PendingTransactionDelay, at)
	}
	if acc.TransactionDelay == 0 {
		return fmt.Sprintf("hot account %s is not an escrow account; set its escrow delay to %d blocks", common.AddressForCopy(hot.ByteValue), hotEscrowDelay)
	}
	if acc.TransactionDelay != hotEscrowDelay {
		return fmt.Sprintf("hot account %s has escrow delay %d blocks; it must be exactly %d", common.AddressForCopy(hot.ByteValue), acc.TransactionDelay, hotEscrowDelay)
	}
	if r := wallet.SendRefusal(keys, false, false, false, nil, false, wallet.TxShape{}); r != "" {
		return fmt.Sprintf("hot account %s is not open (no spare cover): %s", common.AddressForCopy(hot.ByteValue), r)
	}
	return ""
}
