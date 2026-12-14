package handlers

import (
	"encoding/json"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

// The Buy QWD page turns the typed delivery address into the bytes20 the
// Ethereum contract takes (sale.js, qwidAddressHex). It is a second decoder
// of the address text, so it is run against the node's own vectors: every
// address gives its bytes, in both cases and as 0x; everything the node
// refuses, and bare hex, is refused. Needs node; skipped without it.
func TestSaleJSAddressDecoderMatchesVectors(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed: the page's address decoder is not run")
	}
	src, err := os.ReadFile("../static/sale.js")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?s)    function qwidAddressHex\(typed\) \{.*?\n    \}\n`).Find(src)
	if m == nil {
		t.Fatal("sale.js has no qwidAddressHex")
	}
	raw, err := os.ReadFile("../../../common/testdata/addrtext_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Addresses []struct{ Hex, Text, KeyID string }
		Refused   []struct{ Text, Error string }
	}
	if err := json.Unmarshal(raw, &v); err != nil || len(v.Addresses) == 0 || len(v.Refused) == 0 {
		t.Fatalf("vectors: %v", err)
	}
	type c struct {
		In, Want string // Want "" = must throw
	}
	var cases []c
	for _, a := range v.Addresses {
		cases = append(cases, c{a.Text, "0x" + a.Hex}, c{strings.ToUpper(a.Text), "0x" + a.Hex},
			c{" " + a.Text + "\n", "0x" + a.Hex}, c{"0x" + a.Hex, "0x" + a.Hex}, c{"0X" + strings.ToUpper(a.Hex), "0x" + a.Hex},
			c{strings.Replace(strings.ToUpper(a.Text), "K", "\u212a", 1), map[bool]string{true: "", false: "0x" + a.Hex}[strings.Contains(strings.ToUpper(a.Text), "K")]},
			c{a.Hex, ""}, c{a.KeyID, ""}, c{a.Text[:41], ""}, c{a.Text + "q", ""})
		// One character changed: the checksum must catch it.
		b := []byte(a.Text)
		if b[20] == 'q' {
			b[20] = 'p'
		} else {
			b[20] = 'q'
		}
		cases = append(cases, c{string(b), ""})
	}
	for _, r := range v.Refused {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(r.Text)), "0x") {
			continue // the 0x form is judged by its own line above
		}
		cases = append(cases, c{r.Text, ""})
	}
	js, _ := json.Marshal(cases)
	script := string(m) + `
const cases = ` + string(js) + `;
let bad = 0;
for (const c of cases) {
    let got = '';
    try { got = qwidAddressHex(c.In); } catch (e) { got = ''; }
    if (got !== c.Want) { bad++; console.log(JSON.stringify(c.In) + ' -> ' + JSON.stringify(got) + ', want ' + JSON.stringify(c.Want)); }
}
console.log('checked ' + cases.length + ', wrong ' + bad);
process.exit(bad ? 1 : 0);
`
	out, err := exec.Command(nodeBin, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Log(strings.TrimSpace(string(out)))
}

// The website's token table fills the DEX fields from the node's token list,
// whose keys are bare hex; the DEX routes refuse bare hex, so the table hands
// on "0x" and the digits (final review C1).
func TestTokenTablePicksAPrefixedAddress(t *testing.T) {
	src, err := os.ReadFile("../static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	s := string(src)
	if strings.Contains(s, `data-addr="${escapeHtml(addr)}"`) {
		t.Fatal("the token table picks the node's bare hex key, which /api/dex/* refuses")
	}
	if !strings.Contains(s, `data-addr="0x${escapeHtml(addr)}"`) {
		t.Fatal("the token table does not pick 0x and the token's hex")
	}
}
