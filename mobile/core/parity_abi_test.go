//go:build !windows

package core_test

import (
	"bytes"
	"encoding/hex"
	"errors"
	"math/big"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/contracttool"
	"github.com/qwid-org/qwid-node/keyactions"
	"github.com/qwid-org/qwid-node/mobile/core"
	"github.com/qwid-org/qwid-node/rpc/contractreply"
)

func coreCode(err error) core.Code {
	var e *core.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// The app's call data is, byte for byte, what the terminal wallet encodes, and
// a value one refuses the other refuses.
func TestCallDataMatchesTerminalWallet(t *testing.T) {
	if core.MaxCallData != contractreply.MaxCallData {
		t.Fatal("the most call data differs from the API's")
	}
	addr := common.AddressText([20]byte{1, 2, 19: 9})
	max256 := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1)).String()
	long := strings.Repeat("ż", 40)
	for _, c := range []struct {
		sig  string
		args []string
		ok   bool
	}{
		{"name()", nil, true},
		{"transfer(address,uint256)", []string{addr, max256}, true},
		{" transfer( address , uint ) ", []string{"0x" + strings.Repeat("ab", 20), "0xff"}, true},
		{"f(string,uint8,bytes,bool,int)", []string{long, "255", "0x" + strings.Repeat("cd", 33), "true", "-1"}, true},
		{"f(string,string)", []string{"", " a "}, true},
		{"f(bytes4,int8,int8,bytes32)", []string{"0x01020304", "-128", "127", "0x" + strings.Repeat("0e", 32)}, true},
		{"f(bytes)", []string{"0x"}, true},
		{"f(uint8)", []string{"256"}, false},
		{"function f(uint8)", []string{"1"}, false},
		{"f (uint8)", []string{"1"}, false},
		{"f(uint8)", []string{"-1"}, false},
		{"f(int8)", []string{"128"}, false},
		{"f(uint256)", []string{"1.5"}, false},
		{"f(uint256)", []string{"1e3"}, false},
		{"f(uint256)", []string{max256 + "0"}, false},
		{"f(uint256)", []string{""}, false},
		{"f(bool)", []string{"1"}, false},
		{"f(bytes4)", []string{"0x010203"}, false},
		{"f(bytes)", []string{"0102"}, false},
		{"f(address)", []string{addr[:41] + "q"}, false},
		{"f(address)", []string{strings.Repeat("ab", 20)}, false},
		{"f(address)", nil, false},
		{"f(uint256)", []string{"1", "2"}, false},
		{"f(uint7)", []string{"1"}, false},
		{"f(uint264)", []string{"1"}, false},
		{"f(bytes33)", []string{"0x"}, false},
		{"f(uint256 amount)", []string{"1"}, false},
		{"f(uint256,)", []string{"1", ""}, false},
		{"f", nil, false},
	} {
		got, err := core.EncodeCall(c.sig, strings.Join(c.args, "\n"))
		var want []byte
		f, nodeErr := contracttool.FunctionOf("", c.sig)
		if nodeErr == nil {
			want, nodeErr = f.Encode(c.args)
		}
		if (err == nil) != c.ok || (nodeErr == nil) != c.ok || !bytes.Equal(got, want) {
			t.Errorf("%s %q:\n core %x (%v)\n node %x (%v)", c.sig, c.args, got, err, want, nodeErr)
		}
	}
}

func TestCallDataForms(t *testing.T) {
	for _, c := range []struct {
		function, args, want string
		code                 core.Code
	}{
		{"0x06fdde03", "", "06fdde03", ""},
		{"0x", "", "", core.CodeContractData},
		{"0x06fdde0", "", "", core.CodeContractData},
		{"0x06fdde03", "1", "", core.CodeContractData},
		{"0x" + strings.Repeat("00", core.MaxCallData+1), "", "", core.CodeContractData},
		{"name()", "\n", "", core.CodeABIArguments},
		{"f(uint256[])", "[1]", "", core.CodeABIFunction},
		{"f((uint256))", "1", "", core.CodeABIFunction},
	} {
		got, err := core.EncodeCall(c.function, c.args)
		if hex.EncodeToString(got) != c.want || coreCode(err) != c.code {
			t.Errorf("%.20s: %x, %v", c.function, got, err)
		}
	}
	// The line break after the last argument is none.
	a, _ := core.EncodeCall("f(uint256)", "7")
	b, err := core.EncodeCall("f(uint256)", "7\r\n")
	if err != nil || !bytes.Equal(a, b) {
		t.Error("a trailing line break changes the call:", err)
	}
}

func TestInitCode(t *testing.T) {
	word7 := strings.Repeat("00", 31) + "07"
	for _, c := range []struct {
		code, types, args, want string
		err                     core.Code
	}{
		{"0x6001", "", "", "6001", ""},
		{" 6001\n", "uint256", "7", "6001" + word7, ""},
		{"6001", "constructor(uint256)", "7", "6001" + word7, ""},
		{"", "", "", "", core.CodeContractData},
		{"60__$ab$__", "", "", "", core.CodeContractData},
		{"6001", "", "7", "", core.CodeABIArguments},
		{"6001", "f(uint256)", "7", "", core.CodeABIFunction},
		{strings.Repeat("00", core.MaxInitCode), "", "", strings.Repeat("00", core.MaxInitCode), ""},
		{strings.Repeat("00", core.MaxInitCode), "uint256", "7", "", core.CodeContractData},
	} {
		got, err := core.EncodeDeploy(c.code, c.types, c.args)
		if hex.EncodeToString(got) != c.want || coreCode(err) != c.err {
			t.Errorf("%.12q %q: %d bytes, %v", c.code, c.types, len(got), err)
		}
	}
}

// A result reads as the terminal wallet shows it, addresses in the text form.
func TestResultMatchesTerminalWallet(t *testing.T) {
	const sig = "f()(uint256,int8,string,bool,bytes4,bytes,address)"
	addr := common.AddressText([20]byte{7})
	// The same types as arguments give the bytes the contract would return.
	out, err := core.EncodeCall("f(uint256,int8,string,bool,bytes4,bytes,address)",
		"12\n-5\nZażółć \"x\" \u202e \u201d \uff02 \u02ba \u2003 \ufffd \U0001d400\ntrue\n0x01020304\n0xaabb\n"+addr)
	if err != nil {
		t.Fatal(err)
	}
	out = out[4:]
	got, err := core.DecodeResult(sig, out)
	if err != nil {
		t.Fatal(err)
	}
	f, err := contracttool.FunctionOf("", sig)
	if err != nil {
		t.Fatal(err)
	}
	want, err := keyactions.ReadableResult(f.ABI, f.Method.ID, out)
	if err != nil {
		t.Fatal(err)
	}
	lines, nodeLines := strings.Split(got, "\n"), strings.Split(want, "\n")
	if len(lines) != 7 || len(nodeLines) != 7 {
		t.Fatalf("%q\n%q", lines, nodeLines)
	}
	for i := range lines {
		_, node, _ := strings.Cut(nodeLines[i], ": ")
		if lines[i] != node && !(i == 6 && strings.HasPrefix(node, lines[i]+" (")) {
			t.Errorf("value %d: %s, the node's %s", i+1, lines[i], node)
		}
	}
	if want := `"Zażółć \"x\" \u202e \u201d \uff02 \u02ba \u2003 \ufffd \U0001d400"`; lines[2] != want {
		t.Errorf("the text reads %s, want %s", lines[2], want)
	}
	// Whatever a hostile contract returns is an error, never a panic.
	for n := range out {
		core.DecodeResult(sig, out[:n])
		bad := bytes.Clone(out)
		bad[n] = 0xff
		core.DecodeResult(sig, bad)
	}
	for _, bad := range []string{"", strings.Repeat("ff", 32), strings.Repeat("00", 31) + "20"} {
		b, _ := hex.DecodeString(bad)
		if _, err := core.DecodeResult("f()(string)", b); coreCode(err) != core.CodeContractResult {
			t.Errorf("%q read as a string: %v", bad, err)
		}
	}
	if s, err := core.DecodeResult("f()", out); s != "" || err != nil {
		t.Error("no types, but a value:", s, err)
	}
}
