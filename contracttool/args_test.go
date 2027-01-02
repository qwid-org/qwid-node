package contracttool

import (
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/testhome"
	"github.com/qwid-org/qwid-node/keyactions"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

func TestMain(m *testing.M) {
	blocks.UseMemStateBackendForTest()
	os.Exit(testhome.Run(m))
}

func encode(t *testing.T, abiJSON, name string, args ...string) (string, error) {
	t.Helper()
	f, err := FunctionOf(abiJSON, name)
	if err != nil {
		return "", err
	}
	b, err := f.Encode(args)
	return hex.EncodeToString(b), err
}

func word(s string) string { return strings.Repeat("0", 64-len(s)) + s }

func TestEncodeBySignature(t *testing.T) {
	addr := [20]byte{0xab, 19: 0xcd}
	addrWord := word(hex.EncodeToString(addr[:]))
	f64 := strings.Repeat("f", 64)
	for _, c := range []struct {
		sig  string
		args []string
		want string
	}{
		// The first is the well-known ERC-20 selector.
		{"transfer(address,uint256)", []string{common.AddressText(addr), "1000"}, "a9059cbb" + addrWord + word("3e8")},
		{"transfer(address, uint)", []string{"0x" + hex.EncodeToString(addr[:]), "0x3e8"}, "a9059cbb" + addrWord + word("3e8")},
		{"balanceOf(address)(uint256)", []string{common.AddressText(addr)}, "70a08231" + addrWord},
		{"f(uint,uint,int)", []string{"0", "115792089237316195423570985008687907853269984665640564039457584007913129639935", "-1"},
			word("0") + f64 + f64},
		{"f(uint8,int8,int8)", []string{"255", "-128", "127"}, word("ff") + strings.Repeat("f", 62) + "80" + word("7f")},
		{"f(uint64,int64)", []string{"18446744073709551615", "-9223372036854775808"}, word("ffffffffffffffff") + strings.Repeat("f", 48) + "8000000000000000"},
		{"f(uint24,bool)", []string{"16777215", "true"}, word("ffffff") + word("1")},
		{"f(string)", []string{"a, [b]"}, word("20") + word("6") + "612c205b625d" + strings.Repeat("0", 52)},
		{"f(bytes,bytes4)", []string{"0x0102", "0xdeadbeef"}, word("40") + "deadbeef" + strings.Repeat("0", 56) + word("2") + "0102" + strings.Repeat("0", 60)},
		{"f(uint256[],uint8[2])", []string{"[1, 2]", "[3,4]"}, word("60") + word("3") + word("4") + word("2") + word("1") + word("2")},
		{"f(uint256[])", []string{"[]"}, word("20") + word("0")},
	} {
		got, err := encode(t, "", c.sig, c.args...)
		if err != nil {
			t.Errorf("%s %q: %v", c.sig, c.args, err)
			continue
		}
		if strings.HasPrefix(c.sig, "f(") {
			got = got[8:]
		}
		if got != c.want {
			t.Errorf("%s %q encodes as\n%s, want\n%s", c.sig, c.args, got, c.want)
		}
	}
}

func TestListItems(t *testing.T) {
	got, err := splitList(`["a,\"b", [1,2], c]`)
	if err != nil || len(got) != 3 || got[0] != `a,"b` || got[1] != "[1,2]" || got[2] != "c" {
		t.Fatalf("%q, %v", got, err)
	}
	for _, s := range []string{"", "1,2", "[1,2", "[1,,2]", "[1]]", `["a]`, "[1,]", "[[1]", `["a","b\]`, `["\]`} {
		if got, err := splitList(s); err == nil {
			t.Errorf("%q read as %q", s, got)
		}
	}
}

// A type of enormous fixed size is refused before memory is taken for it.
// TestListItemsKeepTheirText: an item is taken as typed or refused, never changed.
func TestListItemsKeepTheirText(t *testing.T) {
	for _, s := range []string{`['a','b']`, `['a,b']`, `['a, b]`, `[a, b']`, `["\ud800"]`, "[\"\xff\"]"} {
		if got, err := splitList(s); err == nil {
			t.Errorf("%q read as %q", s, got)
		}
	}
	for s, want := range map[string]string{`["'a'"]`: "'a'", "[\"\uFFFD\"]": "\uFFFD", `["\uFFFD"]`: "\uFFFD", `["\\ufffd"]`: `\ufffd`, `["\ud83d\ude00"]`: "\U0001F600"} {
		if got, err := splitList(s); err != nil || len(got) != 1 || got[0] != want {
			t.Errorf("%q read as %q, %v", s, got, err)
		}
	}
}

// TestIntegerSizes: the ABI parser takes integers of any size; the chain has 8 to 256 bits.
func TestIntegerSizes(t *testing.T) {
	for typ, ok := range map[string]bool{"uint8": true, "int256": true, "uint512": false, "uint12": false, "uint9999999999999": false, "int2147483648": false} {
		f, err := FunctionOf(`[{"type":"function","name":"f","inputs":[{"name":"x","type":"`+typ+`"}],"outputs":[]}]`, "f")
		if err == nil {
			_, err = f.Encode([]string{"5"})
		}
		if (err == nil) != ok {
			t.Errorf("%s: %v", typ, err)
		}
	}
}

func TestEnormousFixedTypeRefused(t *testing.T) {
	for _, typ := range []string{"uint256[1000000000000]", "uint8[100000][100000]", "uint8[1000000000][]", "bytes1000000000"} {
		f, err := FunctionOf(`[{"type":"function","name":"f","inputs":[{"name":"x","type":"`+typ+`"}],"outputs":[]}]`, "f")
		if err != nil {
			continue
		}
		if _, err = f.Encode([]string{"[1]"}); err == nil || !strings.Contains(err.Error(), "larger than any transaction") {
			t.Errorf("%s: %v", typ, err)
		}
	}
}

// A value that does not fit is refused: abi itself would wrap it into another
// number.
func TestEncodeRefuses(t *testing.T) {
	for _, c := range [][]string{
		{"f(uint8)", "256"}, {"f(uint8)", "-1"}, {"f(int8)", "128"}, {"f(int8)", "-129"},
		{"f(uint256)", "115792089237316195423570985008687907853269984665640564039457584007913129639936"},
		{"f(int256)", "57896044618658097711785492504343953926634992332820282019728792003956564819968"},
		{"f(uint64)", "18446744073709551616"}, {"f(uint256)", "-1"},
		{"f(uint256)", "1e8"}, {"f(uint256)", "1.5"}, {"f(uint256)", ""}, {"f(uint256)", "1_000"}, {"f(uint256)", " 1"},
		{"f(address)", strings.Repeat("07", 20)}, {"f(address)", "0x07"}, {"f(address)", "qwd2abc"},
		{"f(bool)", "1"}, {"f(bytes)", "0102"}, {"f(bytes)", "0x123"}, {"f(bytes4)", "0x0102"},
		{"f(uint8[2])", "[1]"}, {"f(uint8[])", "1"}, {"f(uint8[])", "[1,256]"},
		{"f((uint256,uint256))", "[1,2]"},
		{"f()", "1"}, {"f(uint256)"},
		// No function signature, or one that would name another function.
		{"function f(uint256)", "1"}, {"f (uint256)", "1"}, {"f"}, {""}, {"f("}, {"(uint256)", "1"}, {"f(uint256 amount)", "1"}, {"f(uint256;uint8)", "1", "2"},
		{"f(uint7)", "1"}, {"f(uint512)", "1"}, {"f(uint08)", "1"}, {"f(bytes33)", "0x"}, {"f(amount)", "1"}, {"f(uint256)uint256", "1"},
	} {
		if got, err := encode(t, "", c[0], c[1:]...); err == nil {
			t.Errorf("%q encodes as %s", c, got)
		}
	}
}

const overloaded = `[{"type":"function","name":"f","stateMutability":"payable","inputs":[{"name":"n","type":"uint256"}],"outputs":[]},
{"type":"function","name":"f","stateMutability":"view","inputs":[],"outputs":[{"name":"","type":"uint256"}]},
{"type":"function","name":"g","stateMutability":"nonpayable","inputs":[],"outputs":[]}]`

func TestFunctionOfAnABI(t *testing.T) {
	if _, err := FunctionOf(overloaded, "f"); err == nil || !strings.Contains(err.Error(), "f(uint256)") {
		t.Fatalf("an overloaded name: %v", err)
	}
	f, err := FunctionOf(overloaded, "f(uint)")
	if err != nil || f.Method.Sig != "f(uint256)" || f.PayableRefusal(1) != nil {
		t.Fatalf("%+v, %v", f, err)
	}
	g, err := FunctionOf(overloaded, "g")
	if err != nil || g.PayableRefusal(1) == nil || g.PayableRefusal(0) != nil {
		t.Fatalf("%+v, %v", g, err)
	}
	if _, err := FunctionOf(overloaded, "h()"); err == nil || !strings.Contains(err.Error(), "g()") {
		t.Fatalf("a missing function: %v", err)
	}
	if _, err := FunctionOf("not json", "f"); err == nil {
		t.Fatal("a broken ABI was read")
	}
	for _, bad := range []string{`uint256\u001bc\nREAD ME`, "uint256\x7f", "uint256\u202e"} {
		if _, err := FunctionOf(`[{"type":"function","name":"f","inputs":[{"name":"n","type":"`+bad+`"}],"outputs":[]}]`, "f"); err == nil {
			t.Errorf("an ABI with the type %q was read", bad)
		}
	}
}

func needSolc(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("solc"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("solc is missing")
		}
		t.Skip("solc is not installed")
	}
}

const twoContracts = `// SPDX-License-Identifier: MIT
pragma solidity ^0.8.4;
interface Z { function z() external; }
contract B { uint256 public total; string public name; address public owner;
  constructor(uint256 t, string memory n) payable { total = t; name = n; owner = msg.sender; }
  function add(uint8[] calldata xs) external returns (uint256) { for (uint i = 0; i < xs.length; i++) total += xs[i]; return total; } }
contract A { uint256 public one = 1; }`

func TestCompile(t *testing.T) {
	needSolc(t)
	cs, err := Compile(twoContracts)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 2 || cs[0].Name != "A" || cs[1].Name != "B" {
		t.Fatalf("compiled %+v", cs)
	}
	if _, err := Select(cs, ""); err == nil || !strings.Contains(err.Error(), "A, B") {
		t.Fatalf("two contracts and no name: %v", err)
	}
	if _, err := Select(cs, "Z"); err == nil {
		t.Fatal("an interface was selected")
	}
	for _, src := range []string{"", `import "/etc/passwd";`, "contract C {", "interface I {}", strings.Repeat(" ", MaxSourceBytes+1)} {
		_, err := Compile(src)
		if err == nil {
			t.Errorf("compiled %.40q", src)
		} else if strings.Contains(err.Error(), "qwid-solc-") {
			t.Errorf("the temp directory leaked: %v", err)
		}
	}
}

func TestDecodeBytecode(t *testing.T) {
	if b, err := DecodeBytecode("0x6001\n"); err != nil || len(b) != 2 {
		t.Fatalf("%x, %v", b, err)
	}
	for _, s := range []string{"", "0x", "600", "73__$ab$__63", "[]"} {
		if _, err := DecodeBytecode(s); err == nil {
			t.Errorf("%q read as bytecode", s)
		}
	}
}

// What this package builds, executed by the chain's own block code: the
// constructor and call arguments arrive as typed, the results decode, and the
// contract is at the address computed beforehand.
func TestAgainstTheChainsExecution(t *testing.T) {
	needSolc(t)
	defer account.TakeWriterForTest()()
	logger.InitLogger()
	defer logger.CloseLogger()
	account.ResetStateForTest()
	blocks.InitStateDB()
	alice := common.Address{ByteValue: [20]byte{0x71}}
	account.SetBalance(alice.ByteValue, 1_000_000)

	cs, err := Compile(twoContracts)
	if err != nil {
		t.Fatal(err)
	}
	c, err := Select(cs, "B")
	if err != nil {
		t.Fatal(err)
	}
	code, err := DecodeBytecode(c.Bytecode)
	if err != nil {
		t.Fatal(err)
	}
	ctor, err := ConstructorOf(c.ABI)
	if err != nil {
		t.Fatal(err)
	}
	args, err := ctor.Encode([]string{"40", "a name longer than one word of thirty-two bytes"})
	if err != nil {
		t.Fatal(err)
	}
	run := func(to common.Address, amount, nonce int64, data []byte) (common.Address, []byte) {
		t.Helper()
		tx := transactionsDefinition.Transaction{
			TxData:  transactionsDefinition.TxData{Recipient: to, Amount: amount, OptData: data},
			TxParam: transactionsDefinition.TxParam{Sender: alice, Nonce: nonce}, GasPrice: 10}
		tx.GasUsage = tx.GasUsageEstimate()
		_, ret, addr, _, err := blocks.EvaluateSC(tx, blocks.Block{BaseBlock: blocks.BaseBlock{BaseHeader: blocks.BaseHeader{Height: 100}}})
		if err != nil {
			t.Fatal(err)
		}
		return addr, ret
	}
	initcode := append(code, args...)
	nonce := common.RandomNonce()
	at, _ := run(common.EmptyAddress(), 777, nonce, initcode)
	if want := DeployedAddress(alice, initcode, 777, nonce); at.ByteValue != want.ByteValue {
		t.Fatalf("deployed at %s, computed %s", at.GetHex(), want.GetHex())
	}
	if at.ByteValue == DeployedAddress(alice, initcode, 776, nonce).ByteValue {
		t.Fatal("the amount does not enter the address")
	}
	for _, q := range []struct {
		abi, name string
		args      []string
		want      string
	}{
		{c.ABI, "add", []string{"[1,1]"}, "42"},
		{c.ABI, "total", nil, "42"},
		{"", "total()(uint256)", nil, "42"},
		{"", "name()(string)", nil, `"a name longer than one word of thirty-two bytes"`},
		{c.ABI, "owner()", nil, common.AddressForCopy(alice.ByteValue)},
	} {
		f, err := FunctionOf(q.abi, q.name)
		if err != nil {
			t.Fatal(err)
		}
		data, err := f.Encode(q.args)
		if err != nil {
			t.Fatal(err)
		}
		_, ret := run(at, 0, 1, data)
		if got, err := keyactions.ReadableResult(f.ABI, data, ret); err != nil || got != q.want {
			t.Errorf("%s = %q, %v, want %q", q.name, got, err, q.want)
		}
	}
}

func TestCompileIsStopped(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "solc"), []byte("#!/bin/sh\nsleep 20\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/bin:/usr/bin")
	defer func(d time.Duration) { compileTimeout = d }(compileTimeout)
	compileTimeout = 100 * time.Millisecond
	if _, err := Compile("contract A {}"); err == nil || !strings.Contains(err.Error(), "took more than") {
		t.Fatalf("a compiler that does not end: %v", err)
	}
}

// The ABI parser recurses once per bracket pair: enough of them end the process.
func TestDeeplyNestedTypeRefused(t *testing.T) {
	for depth, ok := range map[int]bool{16: true, 17: false, 100000: false} {
		typ := "uint256" + strings.Repeat("[]", depth)
		if _, err := ParseABI(`[{"type":"function","name":"f","inputs":[{"name":"x","type":"` + typ + `"}],"outputs":[]}]`); (err == nil) != ok {
			t.Errorf("an ABI with %d levels: refused %v", depth, err != nil)
		}
		if _, err := FunctionOf("", "f("+typ+")"); (err == nil) != ok {
			t.Errorf("a signature with %d levels: refused %v", depth, err != nil)
		}
	}
}
