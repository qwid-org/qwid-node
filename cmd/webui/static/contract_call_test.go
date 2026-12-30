package static

import (
	"os"
	"strings"
	"testing"
)

// The server encodes a contract call by the ABI's types (GHSA-f88m-8fh7-6xr7);
// the page encodes nothing itself and never keeps data of other arguments.
func TestPageLeavesContractEncodingToTheServer(t *testing.T) {
	js, err := os.ReadFile("wallet.js")
	if err != nil {
		t.Fatal(err)
	}
	s := string(js)
	i := strings.Index(s, "async function encodeInputData()")
	j := strings.Index(s, "async function callSmartContract()")
	if i < 0 || j < i {
		t.Fatal("the contract functions are not where this test looks for them")
	}
	encode := s[i:j]
	if !strings.Contains(encode, "'/api/smartcontract/encode'") || !strings.Contains(encode, "clearEncodedInput();") {
		t.Error("encodeInputData does not clear the old data and ask the server")
	}
	for _, own := range []string{"parseInt", "padStart", "padEnd", "BigInt"} {
		if strings.Contains(encode, own) {
			t.Errorf("the page encodes arguments itself: %s", own)
		}
	}
	html, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(html), `id="scInputParams" data-change="clearEncodedInput"`) {
		t.Error("changed arguments keep the data of the earlier ones")
	}
}
