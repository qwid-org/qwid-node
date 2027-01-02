package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/contracttool"
	"github.com/qwid-org/qwid-node/keyactions"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// contractCode is what a deploy, call or read runs: the function (or the
// constructor) and the bytes for the EVM.
type contractCode struct {
	name     string // of the compiled contract, "" when not known
	function contracttool.Function
	data     []byte
}

func (r request) runsContract() bool {
	return r.cmd == "deploy" || r.cmd == "call" || r.cmd == "read"
}

// contractArgs reads the arguments that follow the flags. Go's flag package
// stops at the first of them, so a flag written later would silently become an
// argument of the contract: it is refused, unless "--" says it is one.
func (r *request) contractArgs(fs *flag.FlagSet, typed []string) error {
	rest := fs.Args()
	if first := len(typed) - len(rest) - 1; typed[first] != "--" {
		for _, a := range rest {
			if a == "--" {
				return errors.New("-- comes too late: write it before the file or the contract's address")
			}
			name, _, _ := strings.Cut(strings.TrimLeft(a, "-"), "=")
			if strings.HasPrefix(a, "-") && fs.Lookup(name) != nil {
				return fmt.Errorf("%s comes too late: flags go before the first argument (if it is an argument of the contract, write -- before the file or the contract's address)", a)
			}
		}
	}
	if r.abiFile != "" && r.source != "" {
		return errors.New("give -abi or -source, not both")
	}
	if r.cmd == "deploy" {
		if r.binFile == "" {
			if len(rest) == 0 {
				return errors.New("deploy needs a .sol file, or -bin with compiled code")
			}
			if r.abiFile != "" {
				return errors.New("-abi goes with -bin; a .sol file has its own")
			}
			r.source, rest = rest[0], rest[1:]
		}
	} else {
		if len(rest) < 2 {
			return fmt.Errorf("%s needs the contract's address and a function", r.cmd)
		}
		b, err := common.ParseAddressInput(rest[0])
		if err != nil {
			return fmt.Errorf("contract address: %w", err)
		}
		if r.contract, err = common.BytesToAddress(b[:]); err != nil {
			return err
		}
		r.function, rest = rest[1], rest[2:]
	}
	if r.contractName != "" && r.source == "" {
		return errors.New("-contract names a contract of a .sol file")
	}
	r.args = rest
	return nil
}

// prepareContract compiles or loads what a contract command names and encodes
// its arguments.
func (r *request) prepareContract() error {
	if !r.runsContract() {
		return nil
	}
	var abiJSON, bytecode string
	switch {
	case r.source != "":
		src, err := os.ReadFile(r.source)
		if err != nil {
			return err
		}
		cs, err := contracttool.Compile(string(src))
		if err != nil {
			return err
		}
		c, err := contracttool.Select(cs, r.contractName)
		if err != nil {
			return err
		}
		r.code.name, abiJSON, bytecode = c.Name, c.ABI, c.Bytecode
	case r.abiFile != "":
		b, err := os.ReadFile(r.abiFile)
		if err != nil {
			return err
		}
		abiJSON = string(b)
	}
	var err error
	if r.cmd != "deploy" {
		if r.code.function, err = contracttool.FunctionOf(abiJSON, r.function); err != nil {
			return err
		}
		r.code.data, err = r.code.function.Encode(r.args)
		return err
	}
	if r.binFile != "" {
		b, err := os.ReadFile(r.binFile)
		if err != nil {
			return err
		}
		bytecode = string(b)
	}
	code, err := contracttool.DecodeBytecode(bytecode)
	if err != nil {
		return err
	}
	var args []byte
	if abiJSON != "" {
		if r.code.function, err = contracttool.ConstructorOf(abiJSON); err != nil {
			return err
		}
		if args, err = r.code.function.Encode(r.args); err != nil {
			return err
		}
	} else if len(r.args) > 0 {
		return errors.New("constructor arguments of compiled code need its ABI: add -abi <file>")
	}
	r.code.data = append(code, args...)
	return nil
}

// targetRefusal refuses to call an address that runs no contract: the call's
// amount would be a deployment, a stake, a DEX order, recovery data or a
// transfer instead.
func targetRefusal(contract, sender common.Address) error {
	n, err := account.IntDelegatedAccountFromAddress(contract)
	switch {
	case contract.ByteValue == [common.AddressLength]byte{}:
		return errors.New("the zero address is no contract")
	case err == nil:
		return fmt.Errorf("%s is no contract: it is the chain's own account %d, for staking, rewards or the DEX", contract.Text(), n)
	case common.IsRecoveryAddress(contract):
		return fmt.Errorf("%s is no contract: it is a key and recovery address", contract.Text())
	case contract.ByteValue == sender.ByteValue:
		return fmt.Errorf("%s is no contract: it is this wallet's own account", contract.Text())
	}
	return nil
}

// contractGas sets the gas tx declares and refuses, before anything is
// signed, what would only cost its fee: a sender whose contracts do not run,
// a run that fails when it is tried now, or gas and coins that do not suffice.
func contractGas(r request, tx *transactionsDefinition.Transaction, acc account.Account, simulate func(transactionsDefinition.Transaction) (callResult, error)) error {
	if acc.PolicyInForce() {
		return errors.New("this account has an escrow or multisig policy: the chain runs no contract for it, but takes the fee. Use another account")
	}
	if err := transactionsDefinition.InitCodeSizeRefusal(*tx); err != nil {
		return err
	}
	if acc.Balance < tx.TxData.Amount {
		return fmt.Errorf("the balance of %s does not cover the amount %s", qwdText(acc.Balance), qwdText(tx.TxData.Amount))
	}
	least := tx.MinGasUsage()
	sim, err := whileBusy(func() (callResult, error) { return simulate(*tx) })
	usable := err == nil && sim.status == "ok" && sim.gas >= least && sim.gas <= common.MaxGasUsage
	switch {
	case err == nil && sim.status != "ok":
		if !r.force {
			return fmt.Errorf("tried without a transaction, the contract fails: %w. Nothing was sent; -force sends it all the same", sim.refusal())
		}
		fmt.Printf("tried without a transaction, the contract fails: %v\n", sim.refusal())
	case usable && r.gas == 0:
		tx.GasUsage = sim.gas
	case usable && r.gas < sim.gas:
		fmt.Printf("warning: -gas %d is less than the %d this call is expected to need\n", r.gas, sim.gas)
	case !usable && r.gas == 0:
		why := "its answer is no usable figure"
		if err != nil {
			why = err.Error()
		}
		fmt.Printf("the gas could not be tried out (%s): using the estimate\n", why)
	}
	if r.gas != 0 {
		tx.GasUsage = r.gas
	}
	if tx.GasUsage < least || tx.GasUsage > common.MaxGasUsage {
		return fmt.Errorf("the gas must be %d..%d for this transaction, not %d", least, common.MaxGasUsage, tx.GasUsage)
	}
	fee, err := tx.CalcFee()
	if err != nil {
		return err
	}
	total, ok := common.AddInt64Checked(fee, tx.TxData.Amount)
	if !ok || acc.Balance < total {
		return fmt.Errorf("the balance of %s does not cover the amount %s and the fee %s", qwdText(acc.Balance), qwdText(tx.TxData.Amount), qwdText(fee))
	}
	return nil
}

func describeContract(r request, tx transactionsDefinition.Transaction) string {
	var b strings.Builder
	if r.cmd == "deploy" {
		name := r.code.name
		if name == "" {
			name = "from " + r.binFile
		}
		fmt.Fprintf(&b, "deploy contract %s (%d bytes)", name, len(r.code.data))
	} else {
		fmt.Fprintf(&b, "call %s of contract %s", r.code.function.Method.Sig, common.AddressForCopy(r.contract.ByteValue))
	}
	if len(r.args) > 0 {
		fmt.Fprintf(&b, "\narguments: %q", r.args)
	}
	fmt.Fprintf(&b, "\namount sent to the contract: %s", qwdText(r.amount))
	if r.cmd == "deploy" {
		fmt.Fprintf(&b, "\nits address, if the deployment succeeds: %s", common.AddressForCopy(deployedAt(tx).ByteValue))
	}
	return b.String()
}

func deployedAt(tx transactionsDefinition.Transaction) common.Address {
	return contracttool.DeployedAddress(tx.TxParam.Sender, tx.TxData.OptData, tx.TxData.Amount, tx.TxParam.Nonce)
}

// executionStatus is what is known of a sent transaction.
type executionStatus struct {
	included bool           // in a block, nothing outstanding
	result   string         // completed, failed, or "" when none is recorded
	reason   string         // of a failure; the contract may have written it
	contract common.Address // of a deployment, zero when not reported
}

// nodeStatus reads DETS. The outcome counts only for a transaction a block
// holds: before that the output fields are whatever its sender put there.
func nodeStatus(hash common.Hash) (executionStatus, error) {
	reply := query(append([]byte("DETS"), hash.GetBytes()...))
	loc, err := common.DETSLocation(reply)
	if err != nil || loc != "confirmed_db" {
		return executionStatus{}, err
	}
	var tx transactionsDefinition.Transaction
	tx, _, err = tx.GetFromBytes(reply[3+len(loc):])
	if err != nil {
		return executionStatus{}, err
	}
	if tx.Hash != hash {
		return executionStatus{}, errors.New("the node answered another transaction")
	}
	st := executionStatus{included: true, contract: tx.ContractAddress}
	st.result, st.reason = tx.ExecutionResult()
	return st, nil
}

// How long awaitExecution waits for a block (about 30 of them), and how often
// it asks.
var (
	executionWait = 5 * time.Minute
	executionPoll = 3 * time.Second
)

// awaitExecution reports what became of tx, which submit answered with sent.
// A transaction whose sending was not confirmed is looked for all the same.
func awaitExecution(r request, tx transactionsDefinition.Transaction, sent error, status func(common.Hash) (executionStatus, error)) error {
	var unknown unknownOutcome
	if sent != nil {
		if !errors.As(sent, &unknown) {
			return sent
		}
		fmt.Println(sent)
	}
	fmt.Println("waiting for a block to include it...")
	for end := time.Now().Add(executionWait); ; time.Sleep(executionPoll) {
		st, err := status(tx.Hash)
		switch {
		case err != nil || !st.included:
			// No answer and not in a block both mean: not known yet.
		case st.result == "completed":
			fmt.Println("completed")
			if r.cmd != "deploy" {
				return nil
			}
			at := deployedAt(tx)
			if st.contract.ByteValue != at.ByteValue && st.contract.ByteValue != [common.AddressLength]byte{} {
				return unknownOutcome{fmt.Sprintf("transaction %s: the contract must be at %s, but %s was reported. Do not use it before you know why",
					tx.Hash.GetHex(), common.AddressForCopy(at.ByteValue), common.AddressForCopy(st.contract.ByteValue))}
			}
			fmt.Println("contract address:", common.AddressForCopy(at.ByteValue))
			return nil
		case st.result == "failed":
			failed := fmt.Sprintf("the contract failed: %q. The fee is paid; the amount stayed in the account (transaction %s)", st.reason, tx.Hash.GetHex())
			if r.api != "" {
				return apiSays{"the API says " + failed + ". Ask a node or another API before you repeat it"}
			}
			return errors.New(failed)
		default:
			return unknownOutcome{fmt.Sprintf("transaction %s is in a block, but no result of the contract is recorded for it: read the contract before calling it again", tx.Hash.GetHex())}
		}
		if time.Now().After(end) {
			return unknownOutcome{fmt.Sprintf("transaction %s is not in a block after %v. It may still be included, for about a day: "+
				"look it up before you send anything in its place, or both may be carried out", tx.Hash.GetHex(), executionWait)}
		}
	}
}

// viewOutput tells the returned bytes in a VIEW reply from the node's error
// texts. Solidity returns whole 32-byte words.
func viewOutput(reply []byte) ([]byte, error) {
	text := string(reply)
	if text == common.RPCViewBusyReply || strings.HasPrefix(text, common.RPCViewErrorPrefix) ||
		strings.HasPrefix(text, "Invalid signature") || strings.HasPrefix(text, clientrpc.RequestNotSentPrefix) || len(reply)%32 != 0 {
		return nil, fmt.Errorf("the node did not run the call: %q (reads work on the node's own machine)", text)
	}
	return reply, nil
}

// showRead prints what a read returned.
func showRead(r request, res callResult, err error) error {
	if err != nil {
		return err
	}
	if err := res.refusal(); err != nil {
		return fmt.Errorf("the contract refused the read: %w", err)
	}
	out := res.output
	f := r.code.function
	if !f.FromABI && len(f.Method.Outputs) == 0 {
		fmt.Printf("0x%x\n", out)
		if len(out) > 0 {
			fmt.Printf("(add the returned types to read it, for example %q)\n", f.Method.Sig+"(uint256)")
		}
		return nil
	}
	text, err := keyactions.ReadableResult(f.ABI, r.code.data, out)
	if err != nil {
		return fmt.Errorf("%w (0x%x)", err, out)
	}
	fmt.Println(text)
	return nil
}
