package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/params"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

func TestParseContractArgs(t *testing.T) {
	want, c := someAddress(t, 7)
	r, err := parseArgs([]string{"call", "-amount", "1.5", "-gas", "50000", "-yes", c, "move(int256,address)", "-5", c})
	if err != nil || r.contract != want || r.function != "move(int256,address)" || len(r.args) != 2 || r.args[0] != "-5" ||
		r.amount != 150_000_000 || r.gas != 50000 || !r.yes {
		t.Fatalf("%+v, %v", r, err)
	}
	if r, err = parseArgs([]string{"deploy", "-contract", "A", "a.sol", "1"}); err != nil || r.source != "a.sol" || r.contractName != "A" || len(r.args) != 1 {
		t.Fatalf("%+v, %v", r, err)
	}
	if _, err := parseArgs([]string{"deploy", "a.sol", "--", "-gas"}); err == nil {
		t.Error("a -- after the file became an argument of the contract")
	}
	if r, err = parseArgs([]string{"deploy", "-bin", "a.bin", "--", "-gas"}); err != nil || r.binFile != "a.bin" || len(r.args) != 1 || r.args[0] != "-gas" {
		t.Fatalf("%+v, %v", r, err)
	}
	for name, args := range map[string][]string{
		"flag after the file":     {"deploy", "a.sol", "-gas", "5"},
		"flag=value after":        {"call", c, "f()", "--amount=5"},
		"-yes after":              {"call", c, "f()", "-yes"},
		"no file":                 {"deploy"},
		"no function":             {"call", c},
		"bare hex contract":       {"call", strings.Repeat("07", 20), "f()"},
		"abi and source":          {"read", "-abi", "a", "-source", "b", c, "f"},
		"abi with a .sol":         {"deploy", "-abi", "a", "a.sol"},
		"-contract without a sol": {"read", "-contract", "A", c, "f()"},
		"amount on read":          {"read", "-amount", "1", c, "f()"},
		"negative amount":         {"call", "-amount", "-1", c, "f()"},
		"gas 0":                   {"call", "-gas", "0", c, "f()"},
		"gas over the maximum":    {"call", "-gas", "13700001", c, "f()"},
		"gas on send":             {"send", "-gas", "5", "-to", c, "-amount", "1"},
	} {
		if r, err := parseArgs(args); err == nil {
			t.Errorf("%s: %q accepted as %+v", name, args, r)
		}
	}
}

func parsed(t *testing.T, args ...string) request {
	t.Helper()
	r, err := parseArgs(args)
	if err == nil {
		err = r.prepareContract()
	}
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestDeployOfCompiledCode(t *testing.T) {
	dir := t.TempDir()
	bin, abi := filepath.Join(dir, "a.bin"), filepath.Join(dir, "a.abi")
	for p, text := range map[string]string{bin: "0x6001\n", abi: `[{"type":"constructor","stateMutability":"nonpayable","inputs":[{"name":"n","type":"uint8"}]}]`} {
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	me, _ := someAddress(t, 9)
	r := parsed(t, "deploy", "-bin", bin, "-abi", abi, "3")
	tx, err := buildTx(r, me)
	if err != nil || !transactionsDefinition.IsContractDeployment(tx) || !bytes.Equal(tx.TxData.OptData, append([]byte{0x60, 1}, append(make([]byte, 31), 3)...)) {
		t.Fatalf("%x, %v", tx.TxData.OptData, err)
	}
	r.amount = 1
	if _, err := buildTx(r, me); err == nil {
		t.Fatal("an amount for a constructor that takes none")
	}
	bad, err := parseArgs([]string{"deploy", "-bin", bin, "3"})
	if err != nil {
		t.Fatal(err)
	}
	if err := bad.prepareContract(); err == nil || !strings.Contains(err.Error(), "-abi") {
		t.Fatalf("arguments without an ABI: %v", err)
	}
}

// An address that runs no contract would take the amount as something else.
func TestCallRefusesWhatIsNoContract(t *testing.T) {
	me, mine := someAddress(t, 9)
	text := func(a common.Address) string { return common.AddressText(a.ByteValue) }
	for name, to := range map[string]string{
		"zero":              text(common.EmptyAddress()),
		"delegated account": text(common.GetDelegatedAccountAddress(1)),
		"reward account":    text(common.GetDelegatedAccountAddress(257)),
		"DEX":               text(common.GetDelegatedAccountAddress(512)),
		"key registration":  text(common.KeyRegisterAddress),
		"recovery bind":     text(common.RecoveryBindAddress),
		"own account":       mine,
	} {
		if _, err := buildTx(parsed(t, "call", "-amount", "1", to, "f()"), me); err == nil || !strings.Contains(err.Error(), "no contract") {
			t.Errorf("%s: %v", name, err)
		}
	}
	other, c := someAddress(t, 7)
	tx, err := buildTx(parsed(t, "call", "-amount", "1", c, "f()"), me)
	if err != nil || tx.TxData.Recipient != other || tx.TxData.Amount != qwd || len(tx.TxData.OptData) != 4 {
		t.Fatalf("%+v, %v", tx.TxData, err)
	}
}

func TestContractGasRefusals(t *testing.T) {
	me, _ := someAddress(t, 9)
	_, c := someAddress(t, 7)
	r := parsed(t, "call", "-amount", "1", c, "f()")
	check := func(r request, acc account.Account) (transactionsDefinition.Transaction, error) {
		tx, err := buildTx(r, me)
		if err != nil {
			t.Fatal(err)
		}
		tx.GasUsage = tx.GasUsageEstimate()
		return tx, contractGas(r, &tx, acc, func(transactionsDefinition.Transaction) (callResult, error) { return callResult{}, errNotOffered })
	}
	tx, err := check(r, account.Account{Balance: 10 * qwd})
	if err != nil {
		t.Fatal(err)
	}
	cost := qwd + tx.GasPrice*tx.GasUsage
	if _, err := check(r, account.Account{Balance: cost}); err != nil {
		t.Fatalf("exactly enough: %v", err)
	}
	if _, err := check(r, account.Account{Balance: cost - 1}); err == nil {
		t.Fatal("one base unit short was accepted")
	}
	if _, err := check(r, account.Account{Balance: 10 * qwd, TransactionDelay: 5}); err == nil {
		t.Fatal("an escrow account was accepted")
	}
	if _, err := check(r, account.Account{Balance: 10 * qwd, MultiSignNumber: 1, MultiSignAddresses: [][20]byte{{1}}}); err == nil {
		t.Fatal("a multisig account was accepted")
	}
	least := tx.MinGasUsage()
	r.gas = least
	if tx, err = check(r, account.Account{Balance: 10 * qwd}); err != nil || tx.GasUsage != least {
		t.Fatalf("the least gas: %d, %v", tx.GasUsage, err)
	}
	r.gas = least - 1
	if _, err := check(r, account.Account{Balance: 10 * qwd}); err == nil {
		t.Fatal("less gas than the minimum was accepted")
	}
	big := request{cmd: "deploy", gasPrice: 10, code: contractCode{data: make([]byte, params.MaxInitCodeSize+1)}}
	if _, err := check(big, account.Account{Balance: 100 * qwd}); err == nil || !strings.Contains(err.Error(), "initcode") {
		t.Fatalf("too long initcode: %v", err)
	}
}

func TestAwaitExecution(t *testing.T) {
	wait, poll := executionWait, executionPoll
	executionWait, executionPoll = 20*time.Millisecond, time.Millisecond
	defer func() { executionWait, executionPoll = wait, poll }()

	me, _ := someAddress(t, 9)
	wrong, _ := someAddress(t, 8)
	r := request{cmd: "deploy", gasPrice: 10, code: contractCode{data: []byte{0x60}}}
	tx, err := buildTx(r, me)
	if err != nil {
		t.Fatal(err)
	}
	at := deployedAt(tx)
	unsure := unknownOutcome{"no answer"}
	for name, c := range map[string]struct {
		sent error
		st   executionStatus
		err  error
		want int // exit status, 0 for success
		says string
		api  string
	}{
		"completed":             {st: executionStatus{included: true, result: "completed", contract: at}},
		"completed, not sure":   {sent: unsure, st: executionStatus{included: true, result: "completed", contract: at}},
		"another address":       {st: executionStatus{included: true, result: "completed", contract: wrong}, want: 3, says: "Do not use it"},
		"failed":                {st: executionStatus{included: true, result: "failed", reason: "execution reverted: no\x1b[2J"}, want: 1, says: `no\x1b[2J`},
		"failed, says an API":   {st: executionStatus{included: true, result: "failed", reason: "no"}, want: 3, says: "the API says", api: "https://api.test"},
		"refused by an API":     {sent: apiSays{"refused"}, st: executionStatus{included: true, result: "completed"}, want: 3, says: "refused", api: "https://api.test"},
		"no result":             {st: executionStatus{included: true}, want: 3},
		"never included":        {want: 3, says: "look it up"},
		"no answer":             {err: errors.New("Timeout"), want: 3},
		"refused":               {sent: errors.New("rejected"), st: executionStatus{included: true, result: "completed"}, want: 1, says: "rejected"},
		"not sure, never found": {sent: unsure, want: 3},
	} {
		r.api = c.api
		err := awaitExecution(r, tx, c.sent, func(common.Hash) (executionStatus, error) { return c.st, c.err })
		if (err == nil) != (c.want == 0) || (err != nil && exitStatus(err) != c.want) {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if err != nil && (!strings.Contains(err.Error(), c.says) || (c.want == 3 && strings.Contains(err.Error(), "send it again"))) {
			t.Errorf("%s says %q", name, err)
		}
	}
}

func TestViewOutput(t *testing.T) {
	for _, reply := range []string{"Timeout", common.RPCViewBusyReply, common.RPCViewErrorPrefix + "execution reverted (12345678)", "Invalid operation",
		"Private operations only allowed from localhost", "Invalid signature with length 0", "Invalid signature: twelve bytes", "request not sent: no network tag"} {
		if _, err := viewOutput([]byte(reply)); err == nil {
			t.Errorf("%q read as a result", reply)
		}
	}
	if out, err := viewOutput(make([]byte, 64)); err != nil || len(out) != 64 {
		t.Fatalf("%x, %v", out, err)
	}
}
