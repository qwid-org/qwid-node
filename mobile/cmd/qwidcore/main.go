// qwidcore runs the mobile wallet's core on a desktop: the end-to-end script
// (cmd/api/e2e) uses it to act as the phone would, through the same Go
// surface the app binds. It keeps no file and talks to nobody: it prints what
// the caller posts to the API.
//
//	qwidcore selftest
//	qwidcore address  -phrase-file F -chain-tag H -chain-id N [-primary S] [-secondary S]
//	qwidcore opening  ... -gas-price P -height H
//	qwidcore stake|unstake|withdraw ... -account N -amount 1000 -gas-price P -height H
//	qwidcore transfer ... -to ADDR -amount 1.5 -gas-price P -height H
//	qwidcore deploy   ... -data-file F [-gas G] [-amount 1.5] -gas-price P -height H
//	qwidcore call     ... -to CONTRACT -data-file F [-gas G] [-amount 1.5] -gas-price P -height H
//
// Output lines: "ADDRESS <hex>", "KEYIDS <hex>,<hex>", "HASH <hex>",
// "FEE <base units>", "BYTES <hex>".
package main

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	qwidmobile "github.com/qwid-org/qwid-node/mobile/bind"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "qwidcore:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: qwidcore selftest|address|opening|transfer|stake|unstake|withdraw|deploy|call|register-spare|register-vouched [flags]")
	}
	cmd := args[0]
	if cmd == "selftest" {
		if err := qwidmobile.SelfTest(); err != nil {
			return err
		}
		fmt.Println("SELFTEST ok")
		return nil
	}
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	phraseFile := fs.String("phrase-file", "", "file holding the 24-word phrase")
	chainTag := fs.String("chain-tag", "", "the network's chain tag, hex (GET /v1/network)")
	chainID := fs.Int64("chain-id", 0, "required chainId from GET /v1/network")
	primary := fs.String("primary", "Falcon-padded-512", "primary scheme")
	secondary := fs.String("secondary", "MAYO-2", "secondary scheme")
	paused := fs.Bool("primary-paused", false, "the primary scheme is paused")
	to := fs.String("to", "", "recipient address (transfer), contract (call)")
	amount := fs.String("amount", "", "amount in QWD (transfer, stake, unstake, withdraw; optional: deploy, call)")
	slot := fs.String("slot", "secondary", "the key's slot: primary or secondary (register-spare, register-vouched)")
	identitySchemes := fs.String("identity-schemes", "", "the schemes the identity was created under, \"primary,secondary\" (default: the network's)")
	stakeAccount := fs.Int("account", 0, "delegated account 1..255 (stake, unstake, withdraw)")
	dataFile := fs.String("data-file", "", "file holding the contract's initcode (deploy) or calldata (call), hex")
	gas := fs.Int64("gas", 0, "gas to declare (deploy, call); 0: a guess from the size of the data")
	gasPrice := fs.Int64("gas-price", 10, "gas price")
	height := fs.Int64("height", -1, "the node's height (GET /v1/network)")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *chainID < 1 || *chainID > 32767 {
		return fmt.Errorf("provide -chain-id 1..32767 from GET /v1/network alongside -chain-tag")
	}
	phrase, err := os.ReadFile(*phraseFile)
	if err != nil {
		return fmt.Errorf("cannot read the phrase file")
	}
	net, err := qwidmobile.NewNetwork(*chainTag, *chainID, *primary, *secondary, *paused, 0)
	if err != nil {
		return err
	}
	idPrimary, idSecondary, _ := strings.Cut(*identitySchemes, ",")
	w, err := qwidmobile.OpenIdentity(net, phrase, idPrimary, idSecondary)
	for i := range phrase {
		phrase[i] = 0
	}
	if err != nil {
		return err
	}
	defer w.Close()

	var nb [8]byte
	if _, err := rand.Read(nb[:]); err != nil {
		return err
	}
	nonce, now := int64(binary.BigEndian.Uint64(nb[:])>>1), time.Now().Unix()

	var tx *qwidmobile.SignedTx
	switch cmd {
	case "address":
		fmt.Println("ADDRESS", w.Address())
		fmt.Println("ADDRESSTEXT", w.AddressText())
		fmt.Println("KEYIDS", w.KeyIDs())
		fmt.Println("CURRENTKEYIDS", w.CurrentKeyIDs())
		return nil
	case "register-spare", "register-vouched":
		if *slot != "primary" && *slot != "secondary" {
			return fmt.Errorf("-slot is primary or secondary")
		}
		if cmd == "register-spare" {
			tx, err = w.BuildRegisterSpare(*slot == "primary", *gasPrice, *height, now, nonce)
		} else {
			tx, err = w.BuildRegisterVouched(*slot == "primary", *gasPrice, *height, now, nonce)
		}
	case "opening":
		tx, err = w.BuildOpening(*gasPrice, *height, now, nonce)
	case "transfer":
		units, perr := qwidmobile.ParseAmount(*amount)
		if perr != nil {
			return perr
		}
		recipient, perr := addressArg(*to)
		if perr != nil {
			return perr
		}
		tx, err = w.BuildTransfer(recipient, units, *gasPrice, *height, now, nonce)
	case "stake", "unstake", "withdraw":
		units, perr := qwidmobile.ParseAmount(*amount)
		if perr != nil {
			return perr
		}
		build := map[string]func(int, int64, int64, int64, int64, int64) (*qwidmobile.SignedTx, error){
			"stake": w.BuildStake, "unstake": w.BuildUnstake, "withdraw": w.BuildWithdraw}[cmd]
		tx, err = build(*stakeAccount, units, *gasPrice, *height, now, nonce)
	case "deploy", "call":
		text, rerr := os.ReadFile(*dataFile)
		if rerr != nil {
			return fmt.Errorf("cannot read the data file")
		}
		data, derr := hex.DecodeString(strings.TrimPrefix(strings.TrimSpace(string(text)), "0x"))
		if derr != nil {
			return fmt.Errorf("the data file does not hold hex")
		}
		var units int64
		if *amount != "" {
			if units, err = qwidmobile.ParseAmount(*amount); err != nil {
				return err
			}
		}
		if *gas == 0 {
			*gas = qwidmobile.ContractGasEstimate(cmd == "deploy", data)
		}
		if cmd == "deploy" {
			tx, err = w.BuildDeploy(data, units, *gas, *gasPrice, *height, now, nonce)
			break
		}
		contract, perr := addressArg(*to)
		if perr != nil {
			return perr
		}
		tx, err = w.BuildContractCall(contract, data, units, *gas, *gasPrice, *height, now, nonce)
	default:
		return fmt.Errorf("unknown command %q", cmd)
	}
	if err != nil {
		return err
	}
	fmt.Println("HASH", tx.TxHash())
	fmt.Println("FEE", tx.Fee())
	fmt.Println("BYTES", hex.EncodeToString(tx.Bytes()))
	return nil
}

// addressArg is -to as 40 hex digits. It takes what a person would type
// ("qwd2…" or 0x…) and, this being a tool for scripts, bare 40 hex digits too.
func addressArg(text string) (string, error) {
	parsed, err := qwidmobile.ParseAddress(text)
	if err != nil && len(text) == 40 {
		return text, nil
	}
	return parsed, err
}
