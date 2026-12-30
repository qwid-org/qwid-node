package main

import (
	"bytes"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/keyactions"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

const usageText = `usage: qwid <command> [flags] [arguments]

commands:
  balance                                   liquid balance, stake and rewards of the wallet
  register                                  register the wallet's key: opens an unopened account, or adds
                                            the key the chain lacks (the web UI's "Register key")
  send     -to <qwd2… | 0x…> -amount <QWD>  transfer
  stake    -account <1..255> -amount <QWD> [-operator]
  unstake  -account <1..255> -amount <QWD>
  withdraw -account <1..255> -amount <QWD>  withdraw staking rewards
  approve  -tx <64 hex> -to <qwd2… | 0x…>   approve a multisig transfer (as one of its signers)
  vote     -action <pause-primary | unpause-primary | replace-primary | replace-spare> [-scheme <name>]
                                            the node's signature-scheme vote (its own wallet, on the node's machine)
  deploy   [-amount <QWD>] [-gas <n>] [-contract <name>] <file.sol> [constructor arguments]
  deploy   -bin <file> [-abi <file>] [constructor arguments]
                                            create a contract; a .sol file needs solc on the PATH
  call     [-amount <QWD>] [-gas <n>] [-abi <file> | -source <file.sol>] <contract> <function> [arguments]
                                            send a call that changes the contract
  read     [-abi <file> | -source <file.sol>] <contract> <function> [arguments]
                                            ask a contract; free, sends nothing

  A <function> is "transfer(address,uint256)", or just its name with -abi or -source. To read without
  those, add what it returns: "balanceOf(address)(uint256)". Flags go before the file or the contract.

flags of every command:
  -wallet N         wallet number (default 0)
  -node IP          the node's RPC address (default 127.0.0.1)
  -api URL          use a public HTTP API in place of a node (not for vote); signs for the mainnet
  -chain-tag T      with -api: sign for the network with this chain tag instead (64 hex digits)
  -gas-price P      1..100000 (default 10)
  -password-file F  read the wallet password from an owner-only file
  -yes              send without asking

flags of deploy and call:
  -gas N            the gas to declare and pay for: all of it, used or not (default: what a trial
                    run needs and a margin, or an estimate where none can be made)
  -force            send although the trial run fails
  -no-wait          do not wait for the block and the contract's result

exit status: 0 done, 1 refused or the contract failed, 2 wrong command line, 3 sent and the outcome is not known`

// request is one command line, checked.
type request struct {
	cmd          string
	wallet       uint8
	node         string
	gasPrice     int64
	yes          bool
	passwordFile string
	to           common.Address
	amount       int64
	account      int
	operator     bool
	msigTx       common.Hash
	voteAction   string
	scheme       string

	// deploy, call, read (contract.go)
	contract     common.Address
	function     string
	args         []string
	source       string
	contractName string
	binFile      string
	abiFile      string
	gas          int64
	noWait       bool
	force        bool

	api      string   // the HTTP API used in place of a node, "" for none
	chainTag [32]byte // the network signed for through an API
	code     contractCode
}

// parseArgs reads a command line. Amounts are QWD as typed, exact to 8
// decimals (common.ParseUnits: no exponent, no sign); a recipient is text
// (qwd2…) or 0x and 40 hex digits - bare hex carries no checksum and is
// refused.
func parseArgs(args []string) (request, error) {
	if len(args) == 0 {
		return request{}, errors.New("no command")
	}
	r := request{cmd: args[0]}
	switch r.cmd {
	case "balance", "register", "send", "stake", "unstake", "withdraw", "approve", "vote", "deploy", "call", "read":
	default:
		return request{}, fmt.Errorf("unknown command %q", r.cmd)
	}
	fs := flag.NewFlagSet(r.cmd, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	walletN := fs.Int("wallet", 0, "")
	node := fs.String("node", "127.0.0.1", "")
	gasPrice := fs.String("gas-price", "", "")
	yes := fs.Bool("yes", false, "")
	passwordFile := fs.String("password-file", "", "")
	to := fs.String("to", "", "")
	amount := fs.String("amount", "", "")
	acct := fs.Int("account", 0, "")
	operator := fs.Bool("operator", false, "")
	msigTx := fs.String("tx", "", "")
	voteAction := fs.String("action", "", "")
	scheme := fs.String("scheme", "", "")
	gas := fs.Int64("gas", 0, "")
	fs.BoolVar(&r.noWait, "no-wait", false, "")
	fs.StringVar(&r.source, "source", "", "")
	fs.StringVar(&r.contractName, "contract", "", "")
	fs.StringVar(&r.binFile, "bin", "", "")
	fs.StringVar(&r.abiFile, "abi", "", "")
	fs.BoolVar(&r.force, "force", false, "")
	apiURL := fs.String("api", "", "")
	tag := fs.String("chain-tag", mainnetTag, "")
	if err := fs.Parse(args[1:]); err != nil {
		return request{}, err
	}
	if !r.runsContract() && fs.NArg() > 0 {
		return request{}, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if *walletN < 0 || *walletN > 255 {
		return request{}, errors.New("-wallet must be 0..255")
	}
	price, err := keyactions.GasPrice(*gasPrice)
	if err != nil {
		return request{}, fmt.Errorf("-gas-price: %w", err)
	}
	r.wallet, r.node, r.gasPrice, r.yes, r.passwordFile = uint8(*walletN), *node, price, *yes, *passwordFile

	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	allowed := map[string][]string{
		"balance":  {},
		"register": {},
		"send":     {"to", "amount"},
		"stake":    {"account", "amount", "operator"},
		"unstake":  {"account", "amount"},
		"withdraw": {"account", "amount"},
		"approve":  {"tx", "to"},
		"vote":     {"action", "scheme"},
		"deploy":   {"amount", "gas", "no-wait", "force", "contract", "bin", "abi"},
		"call":     {"amount", "gas", "no-wait", "force", "contract", "source", "abi"},
		"read":     {"contract", "source", "abi"},
	}[r.cmd]
	for name := range given {
		switch name {
		case "wallet", "node", "gas-price", "yes", "password-file", "api", "chain-tag":
			continue
		}
		ok := false
		for _, a := range allowed {
			ok = ok || a == name
		}
		if !ok {
			return request{}, fmt.Errorf("-%s does not apply to %s", name, r.cmd)
		}
	}
	if r.cmd == "vote" {
		if *voteAction == "" {
			return request{}, errors.New("-action is required")
		}
		r.voteAction, r.scheme = *voteAction, *scheme
	}

	if given["api"] {
		if r.cmd == "vote" {
			return request{}, errors.New("vote works only with the node's own wallet on the node's machine, not over -api")
		}
		if given["node"] {
			return request{}, errors.New("give -node or -api, not both")
		}
		if r.api, err = checkAPIURL(*apiURL); err != nil {
			return request{}, err
		}
		b, err := hex.DecodeString(*tag)
		if err != nil || len(b) != len(r.chainTag) || bytes.Equal(b, r.chainTag[:]) {
			return request{}, errors.New("-chain-tag must be a network's chain tag, 64 hex digits")
		}
		copy(r.chainTag[:], b)
	} else if given["chain-tag"] {
		return request{}, errors.New("-chain-tag goes with -api: a node names its own network")
	}
	if given["gas"] {
		if *gas < 1 || *gas > common.MaxGasUsage {
			return request{}, fmt.Errorf("-gas must be 1..%d", common.MaxGasUsage)
		}
		r.gas = *gas
	}
	if r.runsContract() {
		if err := r.contractArgs(fs, args); err != nil {
			return request{}, err
		}
		if given["amount"] {
			if r.amount, err = common.ParseUnits(*amount, common.Decimals); err != nil {
				return request{}, fmt.Errorf("-amount: %w", err)
			}
		}
	}

	needTo := r.cmd == "send" || r.cmd == "approve"
	needAmount := r.cmd == "send" || r.cmd == "stake" || r.cmd == "unstake" || r.cmd == "withdraw"
	needAccount := r.cmd == "stake" || r.cmd == "unstake" || r.cmd == "withdraw"
	if needTo {
		if *to == "" {
			return request{}, errors.New("-to is required")
		}
		b, err := common.ParseAddressInput(*to)
		if err != nil {
			return request{}, fmt.Errorf("-to: %w", err)
		}
		if r.to, err = common.BytesToAddress(b[:]); err != nil {
			return request{}, err
		}
	}
	if needAmount {
		if *amount == "" {
			return request{}, errors.New("-amount is required")
		}
		if r.amount, err = common.ParseUnits(*amount, common.Decimals); err != nil {
			return request{}, fmt.Errorf("-amount: %w", err)
		}
		if r.amount <= 0 {
			return request{}, errors.New("-amount must be greater than 0")
		}
	}
	if needAccount {
		if *acct < 1 || *acct > 255 {
			return request{}, errors.New("-account must be a delegated account 1..255")
		}
		r.account = *acct
	}
	if *operator {
		if r.cmd != "stake" {
			return request{}, errors.New("-operator applies to stake only")
		}
		r.operator = true
	}
	if r.cmd == "approve" {
		h, err := hex.DecodeString(*msigTx)
		if err != nil || len(h) != common.HashLength {
			return request{}, errors.New("-tx must be the multisig transfer's hash, 64 hex digits")
		}
		r.msigTx.Set(h)
	}
	return r, nil
}

// buildTx is the unsigned transaction of r from sender: no height, declared
// gas or hash yet (main sets them from the node). Staking operations take the
// web UI's shapes: a stake or unstake goes to the delegated account, a reward
// withdrawal to account+256, both negative amounts for a release; the
// operator flag is OptData {1}.
func buildTx(r request, sender common.Address) (transactionsDefinition.Transaction, error) {
	d := transactionsDefinition.TxData{DelegatedAccountForLocking: common.GetDelegatedAccountAddress(1)}
	p := transactionsDefinition.TxParam{
		ChainID:     common.GetChainID(),
		Sender:      sender,
		SendingTime: common.GetCurrentTimeStampInSecond(),
		Nonce:       common.RandomNonce(),
	}
	switch r.cmd {
	case "send":
		if n, err := account.IntDelegatedAccountFromAddress(r.to); err == nil && n > 0 {
			return transactionsDefinition.Transaction{}, fmt.Errorf("%s is delegated account %d: use stake, unstake or withdraw", r.to.Text(), n)
		}
		d.Recipient, d.Amount = r.to, r.amount
	case "stake":
		d.Recipient, d.Amount = common.GetDelegatedAccountAddress(int16(r.account)), r.amount
		if r.operator {
			d.OptData = []byte{1}
		}
	case "unstake":
		d.Recipient, d.Amount = common.GetDelegatedAccountAddress(int16(r.account)), -r.amount
	case "withdraw":
		d.Recipient, d.Amount = common.GetDelegatedAccountAddress(int16(r.account+256)), -r.amount
	case "approve":
		if err := keyactions.ApprovalRefusal(r.to, 0); err != nil {
			return transactionsDefinition.Transaction{}, err
		}
		d.Recipient = r.to
		p.MultiSignTx = r.msigTx
	case "deploy", "call":
		d.Recipient, d.Amount, d.OptData = common.EmptyAddress(), r.amount, r.code.data
		if r.cmd == "call" {
			if err := targetRefusal(r.contract, sender); err != nil {
				return transactionsDefinition.Transaction{}, err
			}
			d.Recipient = r.contract
		}
		if err := r.code.function.PayableRefusal(r.amount); err != nil {
			return transactionsDefinition.Transaction{}, err
		}
	default:
		return transactionsDefinition.Transaction{}, fmt.Errorf("%s builds no transaction", r.cmd)
	}
	return transactionsDefinition.Transaction{TxData: d, TxParam: p, GasPrice: r.gasPrice}, nil
}
