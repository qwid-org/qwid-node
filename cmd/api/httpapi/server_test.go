package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/qwid-org/qwid-node/cmd/api/index"
	"github.com/qwid-org/qwid-node/cmd/api/node"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

func TestMain(m *testing.M) {
	if err := common.SetChainTag([32]byte{1}); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

// env is a fake node, an index following it, and the API on both.
type env struct {
	t   *testing.T
	f   *node.Fake
	s   index.Store
	ix  *index.Indexer
	cfg Config
	h   http.Handler
}

func newEnv(t *testing.T, cfg Config) *env {
	t.Helper()
	f := node.NewFake([32]byte{1})
	s, err := index.OpenSQLite(filepath.Join(t.TempDir(), "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if err := s.Pin([32]byte{1}); err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, f: f, s: s, cfg: cfg}
	e.ix = index.NewIndexer(f, s, index.NewCrediter(f, s))
	e.h = New(f, s, e.ix, cfg)
	return e
}

// sync indexes up to the fake node's tip.
func (e *env) sync() {
	e.t.Helper()
	for idle := 0; idle < 2; {
		n, err := e.ix.Pass()
		if err != nil {
			e.t.Fatal(err)
		}
		if n == 0 {
			idle++
		} else {
			idle = 0
		}
	}
}

type reply struct {
	Code   int
	Header http.Header
	Body   map[string]any
	Raw    string
}

func (e *env) do(method, path string, body any, hdr ...string) reply {
	e.t.Helper()
	var rd *bytes.Reader
	switch b := body.(type) {
	case nil:
		rd = bytes.NewReader(nil)
	case string:
		rd = bytes.NewReader([]byte(b))
	default:
		j, _ := json.Marshal(b)
		rd = bytes.NewReader(j)
	}
	r := httptest.NewRequest(method, path, rd)
	r.RemoteAddr = "203.0.113.9:4000"
	for i := 0; i+1 < len(hdr); i += 2 {
		if hdr[i] == "RemoteAddr" {
			r.RemoteAddr = hdr[i+1]
			continue
		}
		r.Header.Set(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	out := reply{Code: w.Code, Header: w.Header(), Raw: w.Body.String()}
	json.Unmarshal(w.Body.Bytes(), &out.Body)
	// Applies to the entire route suite, including failures and rate limits.
	id := common.GetChainID()
	if out.Header.Get("X-QWID-Chain-ID") != fmt.Sprint(id) ||
		(out.Code != http.StatusNoContent && out.Body["chainId"] != float64(id)) {
		e.t.Fatalf("%s %s: missing or wrong chain ID for %d: %v %s", method, path, id, out.Header, out.Raw)
	}
	checkDescribed(e.t, out, method, path)
	return out
}

func (e *env) get(path string, hdr ...string) reply { return e.do("GET", path, nil, hdr...) }

func (r reply) errCode() string {
	e, _ := r.Body["error"].(map[string]any)
	c, _ := e["code"].(string)
	return c
}

var serial int64

func addr(b byte) common.Address {
	var a common.Address
	a.ByteValue[0], a.ByteValue[19] = 0xA0, b
	return a
}

func hexAddr(b byte) string { a := addr(b); return hex.EncodeToString(a.ByteValue[:]) }

// mkTx is a distinct, well-formed plain transfer.
func mkTx(t *testing.T, s, r byte, amount int64) transactionsDefinition.Transaction {
	t.Helper()
	tx := transactionsDefinition.EmptyTransaction()
	tx.TxParam.ChainID = common.GetChainID()
	tx.TxParam.Sender, tx.TxData.Recipient, tx.TxData.Amount = addr(s), addr(r), amount
	serial++
	tx.TxParam.Nonce = serial
	tx.GasPrice, tx.GasUsage = 10, 21000
	tx.Signature = common.Signature{ByteValue: make([]byte, common.SignatureLength()+1)}
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	return tx
}

func TestChainIDOnAllRoutes(t *testing.T) {
	saved := common.GetChainID()
	t.Cleanup(func() { common.SetChainID(saved) })
	const origin = "https://wallet.example"
	for _, id := range []int16{1, 23, 137} {
		common.SetChainID(id)
		e := newEnv(t, Config{CORSOrigins: []string{origin}})
		tx := mkTx(t, 1, 2, 5)
		e.f.AddBlock(tx)
		e.sync()
		base := "/v1/accounts/0x" + hexAddr(1)
		for _, path := range []string{
			"/v1/health", "/v1/network", "/v1/blocks/latest", "/v1/blocks/1",
			base, base + "/keys", base + "/transactions", base + "/staking",
			"/v1/validators", "/v1/transactions/" + hexOf(tx.Hash[:]),
		} {
			r := e.get(path, "Origin", origin)
			if r.Code != 200 || r.Header.Get("Access-Control-Expose-Headers") != "X-QWID-Chain-ID" {
				t.Fatalf("chain %d %s: %d %s", id, path, r.Code, r.Raw)
			}
		}
		if r := e.do("POST", "/v1/transactions", rawOf(mkTx(t, 1, 2, 9))); r.Code != 202 {
			t.Fatal(r.Raw)
		}
		q := map[string]any{"addresses": []string{"0x" + hexAddr(1)}}
		if r := e.do("POST", "/v1/deposits/query", q); r.Code != 200 {
			t.Fatal(r.Raw)
		}
		if r := e.get("/v1/missing"); r.Code != 404 {
			t.Fatal(r.Raw)
		}
		if r := e.do("OPTIONS", "/v1/transactions", nil, "Origin", origin); r.Code != 204 || r.Raw != "" {
			t.Fatalf("preflight %d %s", r.Code, r.Raw)
		}
	}
}

func TestErrorShape(t *testing.T) {
	e := newEnv(t, Config{})
	r := e.get("/v1/blocks/notanumber")
	if r.Code != 400 || r.errCode() != "bad_request" {
		t.Fatalf("%d %s", r.Code, r.Raw)
	}
	msg, _ := r.Body["error"].(map[string]any)["message"].(string)
	if msg == "" || r.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("message %q, content type %q", msg, r.Header.Get("Content-Type"))
	}
	if r := e.get("/v1/nothing"); r.Code != 404 || r.errCode() != "not_found" {
		t.Fatalf("unknown route: %d %s", r.Code, r.Raw)
	}
	if r := e.do("POST", "/v1/network", nil); r.Code != 405 || r.errCode() != "bad_request" {
		t.Fatalf("wrong method: %d %s", r.Code, r.Raw)
	}
}

func TestRateLimitPerSource(t *testing.T) {
	e := newEnv(t, Config{})
	for i := 0; i < readLimit; i++ {
		if r := e.get("/v1/health"); r.Code != 200 {
			t.Fatalf("request %d: %d", i+1, r.Code)
		}
	}
	r := e.get("/v1/health")
	if r.Code != 429 || r.errCode() != "rate_limited" || r.Header.Get("Retry-After") == "" {
		t.Fatalf("%d %s retry-after %q", r.Code, r.Raw, r.Header.Get("Retry-After"))
	}
	if r := e.get("/v1/health", "RemoteAddr", "203.0.113.10:1"); r.Code != 200 {
		t.Fatal("another source shares the limit")
	}
}

func TestProxyHeaderOnlyWhenTrusted(t *testing.T) {
	e := newEnv(t, Config{})
	for i := 0; i < readLimit; i++ {
		e.get("/v1/health", "X-Forwarded-For", fmt.Sprintf("198.51.100.%d", i%200))
	}
	if r := e.get("/v1/health", "X-Forwarded-For", "198.51.100.250"); r.Code != 429 {
		t.Fatal("an untrusted X-Forwarded-For moved the request to another source")
	}
	p := newEnv(t, Config{TrustProxy: true})
	for i := 0; i < readLimit; i++ {
		p.get("/v1/health", "X-Forwarded-For", "198.51.100.1")
	}
	if r := p.get("/v1/health", "X-Forwarded-For", "198.51.100.2"); r.Code != 200 {
		t.Fatal("behind a trusted proxy two clients share one limit")
	}
}

func TestAPIKeyRaisesLimit(t *testing.T) {
	sum := sha256.Sum256([]byte("exchange-secret"))
	e := newEnv(t, Config{APIKeyHashes: map[string]string{hex.EncodeToString(sum[:]): "exchange"}})
	for i := 0; i < readLimit+5; i++ {
		if r := e.get("/v1/health", "X-API-Key", "exchange-secret"); r.Code != 200 {
			t.Fatalf("request %d with a key: %d", i+1, r.Code)
		}
	}
	for i := 0; i < readLimit; i++ {
		e.get("/v1/health", "X-API-Key", "wrong")
	}
	if r := e.get("/v1/health", "X-API-Key", "wrong"); r.Code != 429 {
		t.Fatal("an unknown key raised the limit")
	}
}

func TestLimiterTableFailsClosed(t *testing.T) {
	l := newLimiter(3, 2) // 3 a window, 2 keys
	if !l.allow([]string{"a"}, "") || !l.allow([]string{"b"}, "") {
		t.Fatal("first keys refused")
	}
	if l.allow([]string{"c"}, "") {
		t.Fatal("a third key entered a full table")
	}
	if !l.allow([]string{"a"}, "") {
		t.Fatal("a tracked key was refused by a full table")
	}
	l.now = func() int64 { return 1 << 40 } // a later window: old keys expire
	if !l.allow([]string{"c"}, "") {
		t.Fatal("expired keys did not make room")
	}
}

func TestLimiterWideKeyAtFourTimes(t *testing.T) {
	l := newLimiter(2, 100)
	// Six /64s of one /48: the /48 key takes 4 x 2 = 8.
	n := 0
	for i := 0; i < 6; i++ {
		for j := 0; j < 2; j++ {
			if l.allow([]string{fmt.Sprintf("net64-%d", i), "net48"}, "") {
				n++
			}
		}
	}
	if n != 8 {
		t.Fatalf("%d allowed through one /48, want 8", n)
	}
}

func TestCORSOnlyListedOrigin(t *testing.T) {
	e := newEnv(t, Config{CORSOrigins: []string{"https://wallet.example"}})
	if r := e.get("/v1/health", "Origin", "https://wallet.example"); r.Header.Get("Access-Control-Allow-Origin") != "https://wallet.example" {
		t.Fatal("listed origin not allowed")
	}
	if r := e.get("/v1/health", "Origin", "https://evil.example"); r.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("unlisted origin allowed")
	}
	r := e.do("OPTIONS", "/v1/transactions", nil, "Origin", "https://wallet.example", "Access-Control-Request-Method", "POST")
	if r.Code != 204 || r.Header.Get("Access-Control-Allow-Methods") == "" {
		t.Fatalf("preflight: %d %v", r.Code, r.Header)
	}
	none := newEnv(t, Config{})
	if r := none.get("/v1/health", "Origin", "https://wallet.example"); r.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("the default allows an origin")
	}
}

func TestConfirmationsFinalAt129(t *testing.T) {
	if n, final := confirmations(100, 100); n != 1 || final {
		t.Fatal(n, final)
	}
	if n, final := confirmations(227, 100); n != 128 || final {
		t.Fatal(n, final)
	}
	if n, final := confirmations(228, 100); n != 129 || !final {
		t.Fatal(n, final)
	}
	if n, final := confirmations(100, -1); n != 0 || final {
		t.Fatal("no credit height, no confirmations")
	}
}

// txtAddr is addr(b) as a person reads it ("qwd2…").
func txtAddr(b byte) string { return common.AddressText(addr(b).ByteValue) }

// addressFieldNames: reply fields that hold an account address.
var addressFieldNames = map[string]bool{"address": true, "sender": true, "recipient": true, "operator": true,
	"pendingOperator": true, "counterparty": true, "producer": true}

// keyIDFieldNames: reply fields that hold a key id.
var keyIDFieldNames = map[string]bool{"keyId": true, "spareCommit": true, "sparePending": true}

// requireAddressText walks a reply: every address field holds the text form
// and has a "<name>Hex" sibling naming the same 20 bytes; an empty address
// is empty in both.
func requireAddressText(t *testing.T, where string, v any) (seen int) {
	t.Helper()
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			seen += requireAddressText(t, where, e)
		}
	case map[string]any:
		for k, e := range x {
			if !addressFieldNames[k] && !keyIDFieldNames[k] {
				seen += requireAddressText(t, where, e)
				continue
			}
			text, _ := e.(string)
			hexSibling, has := x[k+"Hex"].(string)
			if !has {
				t.Errorf("%s: %q has no %sHex sibling", where, k, k)
				continue
			}
			if text == "" && hexSibling == "" {
				continue
			}
			seen++
			var got [20]byte
			var err error
			if keyIDFieldNames[k] {
				got, err = common.ParseKeyIDText(text)
			} else {
				got, err = common.ParseAddressText(text)
			}
			if err != nil || hex.EncodeToString(got[:]) != hexSibling {
				t.Errorf("%s: %s = %q with %sHex = %q (%v)", where, k, text, k, hexSibling, err)
			}
		}
	}
	return seen
}
