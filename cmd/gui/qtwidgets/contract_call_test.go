package qtwidgets

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/crypto"
)

// A contract call shows its values, with the hex kept; an error stays as sent.
func TestContractCallText(t *testing.T) {
	const abi = `[{"type":"function","name":"ticketsSold","inputs":[],"outputs":[{"type":"uint256","name":""}]}]`
	call := crypto.Keccak256([]byte("ticketsSold()"))[:4]
	three := strings.Repeat("0", 63) + "3"
	if m, out := contractCallText(abi, call, three); m != "3" || !strings.Contains(out, "Result:\n3\n") || !strings.HasSuffix(out, three) {
		t.Errorf("value: %q, %q", m, out)
	}
	if m, out := contractCallText("", call, three); !strings.HasPrefix(m, "Not decoded: ") || !strings.HasSuffix(out, three) {
		t.Errorf("no ABI: %q, %q", m, out)
	}
	if m, out := contractCallText(abi, call, "VIEW: execution reverted"); m != "VIEW: execution reverted" || out != m {
		t.Errorf("error: %q, %q", m, out)
	}
}

// GHSA-rvf6-4wrg-qwvh: data that is not hex is refused, never dropped.
func TestContractDataRefusesWhatIsNotHex(t *testing.T) {
	for _, bad := range []string{"0x01ff", "01f", "01 ff", "01\nff", "zz"} {
		if d, err := contractData(bad); err == nil || d != nil {
			t.Errorf("%q: %x, %v", bad, d, err)
		}
	}
	for text, want := range map[string]string{"": "", " \n": "", "01ff": "\x01\xff", "01FF\n": "\x01\xff"} {
		if d, err := contractData(text); err != nil || string(d) != want {
			t.Errorf("%q: %x, %v", text, d, err)
		}
	}
}

// GHSA-f88m-8fh7-6xr7 in the Qt wallet: every argument is encoded by its type
// or refused, none is left out.
func TestContractInput(t *testing.T) {
	const abi = `[{"type":"function","name":"transfer","inputs":[{"type":"address","name":"to"},{"type":"uint256","name":"amount"}],"outputs":[{"type":"bool","name":""}]},
		{"type":"function","name":"f","inputs":[{"type":"int256","name":"n"}],"outputs":[]},
		{"type":"function","name":"g","inputs":[{"type":"string","name":"s"}],"outputs":[]},
		{"type":"function","name":"h","inputs":[{"type":"bytes4","name":"b"},{"type":"bool","name":"x"}],"outputs":[]},
		{"type":"function","name":"total","inputs":[],"outputs":[{"type":"uint256","name":""}]}]`
	zeros := func(n int) string { return strings.Repeat("0", n) }
	const to = "c718a110f16e19f1b4df217d186f7afa2f3d9b46"
	twenty := "a9059cbb" + zeros(24) + to + zeros(47) + "1158e460913d00000"
	for _, c := range []struct{ item, args, want string }{
		{"transfer(address,uint256)=bool", "0x" + to + ",20000000000000000000", twenty},
		{"transfer(address,uint256)=bool", "0x" + to + ", 20000000000000000000", twenty},
		{"transfer(address,uint256)=bool", "qwd2cuv2zy83dcvlrdxly973smm6lghnmx6xrfl2wt,20000000000000000000", twenty},
		{"f(int256)=", "-5", strings.Repeat("f", 63) + "b"},
		{"g(string)=", `"hi"`, zeros(62) + "20" + zeros(63) + "2" + "6869" + zeros(60)},
		{"h(bytes4,bool)=", "0x01020304,true", "01020304" + zeros(56) + zeros(63) + "1"},
		{"total()=uint256", "", ""},
	} {
		data, readable, err := contractInput(abi, c.item, c.args)
		if err != nil || !strings.HasSuffix(data, c.want) || len(data)%64 != 8 || readable == "" {
			t.Errorf("%s with %s: %s, %q, %v", c.item, c.args, data, readable, err)
		}
	}
	for _, args := range []string{"", "0x" + to, "0x" + to + ",abc", "0x" + to + ",-1", "0x" + to + ",1,2", "nobody,1"} {
		if data, _, err := contractInput(abi, "transfer(address,uint256)=bool", args); err == nil || data != "" {
			t.Errorf("transfer with %q: %s, %v", args, data, err)
		}
	}
	if functionTypes("transfer(address,uint256)=bool") != "address,uint256" || functionTypes("total()=uint256") != "" {
		t.Error("the types shown in the input line")
	}
}
