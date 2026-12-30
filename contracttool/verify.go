package contracttool

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/qwid-org/qwid-node/core/abi"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// VerifiedSource is a contract's source that compiles to the code its
// deployment carries: the file cmd/verifySource writes and the explorer shows.
type VerifiedSource struct {
	Address         string          `json:"address"` // 40 hex digits
	Name            string          `json:"name"`
	Source          string          `json:"source"`
	ABI             json.RawMessage `json:"abi"`
	Compiler        string          `json:"compiler"`
	Settings        string          `json:"settings"`
	Deployment      string          `json:"deployment"`      // transaction hash
	ConstructorArgs string          `json:"constructorArgs"` // hex, as encoded after the code
}

// MaxVerifiedBytes bounds the file of a VerifiedSource.
const MaxVerifiedBytes = 4 * MaxSourceBytes

// Characters that make text read in another order than it is compiled.
const bidiControls = "\u061c\u200e\u200f\u202a\u202b\u202c\u202d\u202e\u2066\u2067\u2068\u2069"

// VerifySource recompiles source and compares it with tx, a deployment a block
// holds. The contract's address is made from the creation code, so an equal
// code settles what was deployed there. Anything but the exact code is an
// error that says what differs.
func VerifySource(tx transactionsDefinition.Transaction, source, name string) (VerifiedSource, error) {
	none := VerifiedSource{}
	if !transactionsDefinition.IsContractDeployment(tx) {
		return none, errors.New("the transaction deploys no contract")
	}
	if result, reason := tx.ExecutionResult(); result != "completed" {
		return none, fmt.Errorf("the deployment did not complete (%q %q): there is no contract", result, reason)
	}
	at := DeployedAddress(tx.TxParam.Sender, tx.TxData.OptData, tx.TxData.Amount, tx.TxParam.Nonce)
	if tx.ContractAddress.ByteValue != at.ByteValue {
		return none, fmt.Errorf("the node names the contract %s, but this deployment creates %s", tx.ContractAddress.GetHex(), at.GetHex())
	}
	if strings.ContainsAny(source, bidiControls) {
		return none, errors.New("the source holds characters that change the direction of text: it would not read as it compiles")
	}
	if !utf8.ValidString(source) {
		return none, errors.New("the source is not UTF-8 text: it could not be shown as it is")
	}
	cs, err := Compile(source)
	if err != nil {
		return none, err
	}
	c, err := Select(cs, name)
	if err != nil {
		return none, err
	}
	code, err := DecodeBytecode(c.Bytecode)
	if err != nil {
		return none, err
	}
	args, ok := bytes.CutPrefix(tx.TxData.OptData, code)
	if !ok {
		return none, difference(tx.TxData.OptData, code, c)
	}
	ctor, err := ConstructorOf(c.ABI)
	if err != nil {
		return none, err
	}
	if !encodes(ctor.Method.Inputs, args) {
		return none, fmt.Errorf("the code is the same, but the %d bytes after it are not the constructor's arguments (%s)", len(args), typeList(ctor.Method.Inputs))
	}
	return VerifiedSource{
		Address: at.GetHex(), Name: c.Name, Source: source, ABI: json.RawMessage(c.ABI), Compiler: c.Compiler,
		Settings: "EVM version " + evmVersion + ", optimizer off", Deployment: tx.Hash.GetHex(), ConstructorArgs: hex.EncodeToString(args),
	}, nil
}

// encodes reports whether data is exactly the encoding of values of in. abi
// ignores bytes it does not need, so the values are encoded again.
func encodes(in abi.Arguments, data []byte) (ok bool) {
	if len(in) == 0 {
		return len(data) == 0
	}
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	values, err := in.Unpack(data)
	if err != nil {
		return false
	}
	again, err := in.Pack(values...)
	return err == nil && bytes.Equal(again, data)
}

// solcEntry opens the compiler's version in the metadata solc ends the code
// with: the CBOR key "solc" and three bytes.
var solcEntry = []byte("dsolcC")

// difference says why the deployed creation code is not the compiled one. It
// only words a refusal.
func difference(deployed, code []byte, c Contract) error {
	if i, j := bytes.LastIndex(deployed, solcEntry), bytes.LastIndex(code, solcEntry); i >= 0 && j >= 0 {
		was, is := deployed[i+len(solcEntry):], code[j+len(solcEntry):]
		if len(was) >= 3 && len(is) >= 3 && !bytes.Equal(was[:3], is[:3]) {
			return fmt.Errorf("another compiler version: the contract was compiled with solc %d.%d.%d, this is solc %s", was[0], was[1], was[2], c.Compiler)
		}
	}
	// The code's last two bytes are the length of the metadata before them.
	if n := len(code); n > 2 {
		if body := n - 2 - (int(code[n-2])<<8 | int(code[n-1])); body > 0 && bytes.HasPrefix(deployed, code[:body]) {
			return fmt.Errorf("only the metadata differs: %s has the same instructions, but its source text (a comment, a name, a space) or a setting is not the one that was deployed", c.Name)
		}
	}
	return fmt.Errorf("the code differs: %s is another contract, or was compiled with other settings (here: EVM version %s, optimizer off)", c.Name, evmVersion)
}
