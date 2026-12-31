package handlers

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/contracttool"
)

const hostileSource = `// </pre><script>alert(1)</script><img src=x onerror="alert('2')"> &lt;`

func putSource(t *testing.T, name string, v contracttool.VerifiedSource) {
	t.Helper()
	b, err := json.Marshal(v)
	if err == nil {
		err = os.WriteFile(filepath.Join(SourceDir, name), b, 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestVerifiedSource(t *testing.T) {
	a, text, hx := testAddr()
	asked := answerCalls(t, a)
	t.Cleanup(func() { SourceDir = "" })
	view := func(in string) (int, any) {
		code, m, _ := get(GetSource, "/api/source?address="+in)
		if code != 200 {
			return code, nil
		}
		return code, any(m)
	}
	if code, v := view(text); code != 404 || v != nil {
		t.Fatalf("no directory set: %d %v", code, v)
	}
	SourceDir = filepath.Join(t.TempDir(), "sources")
	if err := os.Mkdir(SourceDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if code, v := view(text); code != 404 || v != nil {
		t.Fatalf("no file: %d %v", code, v)
	}
	rec := contracttool.VerifiedSource{Address: hx, Name: "A", Source: hostileSource, ABI: json.RawMessage(`[]`), Compiler: "0.8.24"}
	putSource(t, hx+".json", rec)
	for _, in := range []string{text, strings.ToUpper(text), "0x" + strings.ToUpper(hx), hx} {
		code, v := view(in)
		if m, ok := v.(map[string]any); code != 200 || !ok || m["source"] != hostileSource || m["compiler"] != "0.8.24" {
			t.Fatalf("%s: %d %v", in, code, v)
		}
	}

	// Nothing but an address reaches the directory, or the node.
	putSource(t, "../secret.json", rec)
	// The account's page says there is one, without carrying it.
	if code, m, raw := get(GetAccount, "/api/account?address="+text); code != 200 || m["hasSource"] != true || strings.Contains(raw, "alert(1)") {
		t.Errorf("the account: %d %v", code, m["hasSource"])
	}
	n := len(*asked)
	for _, in := range []string{"../secret", "..%2Fsecret", "..%2F..%2Fsecret.json", hx + "%2F..%2F..%2Fsecret", hx + ".json", hx + "%00", "%2Fetc%2Fpasswd", ""} {
		if code, v := view(in); code != 400 || v != nil {
			t.Errorf("%q: %d %v, want 400", in, code, v)
		}
	}
	if len(*asked) != n {
		t.Error("a hostile address reached the node")
	}

	// A file that is not this contract's record leaves the page without one.
	other := rec
	other.Address = strings.Repeat("ab", 20)
	putSource(t, hx+".json", other)
	if code, v := view(text); code != 404 || v != nil {
		t.Errorf("another contract's file: %d %v", code, v)
	}
	big := rec
	big.Source = strings.Repeat("x", contracttool.MaxVerifiedBytes)
	putSource(t, hx+".json", big)
	if code, v := view(text); code != 404 || v != nil {
		t.Errorf("a file over the bound: %d", code)
	}
	if err := os.WriteFile(filepath.Join(SourceDir, hx+".json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, v := view(text); code != 404 || v != nil {
		t.Errorf("a broken file: %d %v", code, v)
	}
}

// The page's own functions, run on a record whose every field is markup.
func TestSourceCardEscapesMarkup(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed: the page's source card is not run")
	}
	js, err := os.ReadFile("../static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	script := ""
	for _, name := range []string{"esc", "verifiedSourceHtml"} {
		f := regexp.MustCompile(`(?s)\nfunction ` + name + `\(v\) \{.*?\n\}\n`).Find(js)
		if f == nil {
			t.Fatalf("app.js has no %s", name)
		}
		script += string(f)
	}
	abi, _ := json.Marshal([]string{hostileSource})
	rec, _ := json.Marshal(contracttool.VerifiedSource{Address: hostileSource, Name: hostileSource, Source: hostileSource, ABI: abi,
		Compiler: hostileSource, Settings: hostileSource, Deployment: hostileSource, ConstructorArgs: hostileSource})
	script += "process.stdout.write(verifiedSourceHtml(undefined) + '|' + verifiedSourceHtml(" + string(rec) + "));"
	out, err := exec.Command(nodeBin, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	html, ok := strings.CutPrefix(string(out), "|")
	if !ok {
		t.Fatal("a card is shown without a record")
	}
	for _, bad := range []string{"<script", "<img", `onerror="`, "alert('", "// </pre>"} {
		if strings.Contains(html, bad) {
			t.Errorf("the card holds %q", bad)
		}
	}
	if !strings.Contains(html, "Source verified") ||
		!strings.Contains(html, `<pre class="source">// &lt;/pre&gt;&lt;script&gt;alert(1)&lt;/script&gt;&lt;img src=x onerror=&quot;alert(&#39;2&#39;)&quot;&gt; &amp;lt;</pre>`) {
		t.Errorf("the source is not shown as written:\n%s", html)
	}
}
