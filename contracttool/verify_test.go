package contracttool

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// deployedTx is a deployment of data as a node answers it from a block.
func deployedTx(data []byte) transactionsDefinition.Transaction {
	tx := transactionsDefinition.Transaction{
		TxData:  transactionsDefinition.TxData{Recipient: common.EmptyAddress(), Amount: 5, OptData: data},
		TxParam: transactionsDefinition.TxParam{Sender: common.Address{ByteValue: [20]byte{0x71}}, Nonce: 9},
	}
	tx.ContractAddress = DeployedAddress(tx.TxParam.Sender, data, 5, 9)
	tx.RecordExecution("", nil)
	return tx
}

func refused(t *testing.T, what string, tx transactionsDefinition.Transaction, source, name, why string) {
	t.Helper()
	v, err := VerifySource(tx, source, name)
	if err == nil || !strings.Contains(err.Error(), why) {
		t.Errorf("%s: %v, want %q", what, err, why)
	}
	if v.Address != "" || v.Source != "" {
		t.Errorf("%s: a refusal carries a record", what)
	}
}

// What is wrong with the transaction itself is refused before any compiling.
func TestVerifySourceRefusesTheTransaction(t *testing.T) {
	failed := deployedTx([]byte{1})
	failed.RecordExecution("", errors.New("execution reverted"))
	refused(t, "a failed deployment", failed, twoContracts, "A", "did not complete")
	unknown := deployedTx([]byte{1})
	unknown.OutputLogs = nil
	refused(t, "no recorded outcome", unknown, twoContracts, "A", "did not complete")
	call := deployedTx([]byte{1})
	call.TxData.Recipient = common.Address{ByteValue: [20]byte{1}}
	refused(t, "a call", call, twoContracts, "A", "deploys no contract")
	elsewhere := deployedTx([]byte{1})
	elsewhere.ContractAddress.ByteValue[0] ^= 1
	refused(t, "another address", elsewhere, twoContracts, "A", "this deployment creates")
	for _, r := range "\u202e\u200b\u200c\u200d\u2060\ufeff\u00ad\u3164\ufe0f\u2028\x00\a\v\f\r" {
		refused(t, "an unseen character", deployedTx([]byte{1}), "// \n/* only the owner *"+string(r)+"/ require(msg.sender == owner); /* */\n"+twoContracts, "A",
			fmt.Sprintf("line 2 of the source holds the invisible character %U", r))
	}
	if r, _, found := unseenRune("contract C {\r\n\t// za\u017c\u00f3\u0142\u0107 \u2215 \u65e5\u672c\r\n}"); found {
		t.Errorf("%U is refused", r)
	}
	if got := NonASCIILines("a\n/* x *\u2215 y\nb"); len(got) != 1 || got[0] != `2: "/* x *\u2215 y"` {
		t.Errorf("lines outside ASCII: %q", got)
	}
	refused(t, "no UTF-8", deployedTx([]byte{1}), "// \xff\n"+twoContracts, "A", "UTF-8")
}

func TestVerifySource(t *testing.T) {
	needSolc(t)
	cs, err := Compile(twoContracts)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := DecodeBytecode(cs[0].Bytecode)
	b, _ := DecodeBytecode(cs[1].Bytecode)
	ctor, err := ConstructorOf(cs[1].ABI)
	if err != nil {
		t.Fatal(err)
	}
	args, err := ctor.Encode([]string{"40", "a name longer than one word of thirty-two bytes"})
	if err != nil {
		t.Fatal(err)
	}
	join := func(parts ...[]byte) (all []byte) {
		for _, p := range parts {
			all = append(all, p...)
		}
		return all
	}

	tx := deployedTx(a)
	v, err := VerifySource(tx, twoContracts, "A")
	if err != nil {
		t.Fatal(err)
	}
	if v.Address != tx.ContractAddress.GetHex() || v.Name != "A" || v.Source != twoContracts || string(v.ABI) != cs[0].ABI ||
		v.ConstructorArgs != "" || !strings.HasPrefix(v.Compiler, "0.") || !strings.Contains(v.Settings, "paris") {
		t.Fatalf("%+v", v)
	}
	if v, err = VerifySource(deployedTx(join(b, args)), twoContracts, "B"); err != nil || v.ConstructorArgs != hex.EncodeToString(args) {
		t.Fatalf("with constructor arguments: %+v, %v", v, err)
	}

	refused(t, "bytes after a contract without a constructor", deployedTx(join(a, make([]byte, 32))), twoContracts, "A", "not the constructor's arguments")
	refused(t, "missing arguments", deployedTx(b), twoContracts, "B", "not the constructor's arguments")
	refused(t, "cut arguments", deployedTx(join(b, args[:len(args)-32])), twoContracts, "B", "not the constructor's arguments")
	refused(t, "bytes after the arguments", deployedTx(join(b, args, []byte{1})), twoContracts, "B", "not the constructor's arguments")

	refused(t, "a changed constant", tx, strings.Replace(twoContracts, "one = 1", "one = 2", 1), "A", "the code differs")
	refused(t, "a comment", tx, twoContracts+"\n// hello", "A", "only the metadata differs")
	refused(t, "the other contract", tx, twoContracts, "B", "the code differs")
	refused(t, "a name it lacks", tx, twoContracts, "C", `no contract "C"`)
	refused(t, "no name", tx, twoContracts, "", "A, B")

	older := append([]byte{}, a...)
	i := strings.LastIndex(string(older), string(solcEntry)) + len(solcEntry)
	copy(older[i:], []byte{0, 8, 1})
	refused(t, "another compiler", deployedTx(older), twoContracts, "A", "compiled with solc 0.8.1")
}
