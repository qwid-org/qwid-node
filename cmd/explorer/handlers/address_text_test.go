package handlers

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
)

// answerCalls answers the explorer's node calls until the test ends: a DETS
// or ACCS for addr gets an account of that address / no positions, anything
// else "TX" (unknown). It records the 20 bytes each DETS asked about.
func answerCalls(t *testing.T, addr [20]byte) *[][]byte {
	t.Helper()
	asked := &[][]byte{}
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			case req := <-clientrpc.InRPC:
				var reply []byte
				switch {
				case bytes.Contains(req, []byte("DETS")) && bytes.HasSuffix(req, addr[:]):
					*asked = append(*asked, append([]byte{}, req[len(req)-20:]...))
					reply = append([]byte("AC"), account.EncodeAccountReply(addr, account.Account{Balance: 500000000, Address: addr}, 0, 0)...)
				case bytes.Contains(req, []byte("ACCS")):
					reply = account.EncodePositions(nil)
				default:
					reply = []byte("TX")
				}
				clientrpc.OutRPC <- reply
			}
		}
	}()
	t.Cleanup(func() { close(stop); <-done })
	return asked
}

func get(h http.HandlerFunc, url string) (int, map[string]any, string) {
	rr := httptest.NewRecorder()
	h(rr, httptest.NewRequest(http.MethodGet, url, nil))
	var m map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &m)
	return rr.Code, m, rr.Body.String()
}

func testAddr() ([20]byte, string, string) {
	var a [20]byte
	for i := range a {
		a[i] = byte(0x40 + i)
	}
	return a, common.AddressText(a), hex.EncodeToString(a[:])
}

// The explorer is read-only: the text form, 0x and bare hex (old links) all
// name the same account, and the reply shows the text form with the hex.
func TestExplorerAccountByEveryForm(t *testing.T) {
	a, text, hx := testAddr()
	asked := answerCalls(t, a)
	for _, in := range []string{text, strings.ToUpper(text), "0x" + hx, hx} {
		code, m, body := get(GetAccount, "/api/account?address="+in)
		if code != 200 || m["address"] != text || m["addressHex"] != hx {
			t.Fatalf("%s: %d %s", in, code, body)
		}
	}
	if len(*asked) != 4 {
		t.Fatalf("%d account lookups reached the node, want 4", len(*asked))
	}
}

func TestExplorerSearchFindsTextAddress(t *testing.T) {
	a, text, hx := testAddr()
	answerCalls(t, a)
	for _, in := range []string{text, "0x" + hx, hx} {
		code, m, body := get(Search, "/api/search?q="+in)
		res, _ := m["result"].(map[string]any)
		if code != 200 || m["type"] != "account" || res["address"] != text || res["addressHex"] != hx {
			t.Fatalf("%s: %d %s", in, code, body)
		}
	}
}

// A mistyped address is told so; it is not "not found".
func TestExplorerRefusesMistypedText(t *testing.T) {
	a, text, _ := testAddr()
	asked := answerCalls(t, a)
	b := []byte(text)
	if b[20] == 'q' {
		b[20] = 'p'
	} else {
		b[20] = 'q'
	}
	for name, h := range map[string]http.HandlerFunc{"/api/account?address=": GetAccount, "/api/search?q=": Search} {
		code, _, body := get(h, name+string(b))
		if code != 400 || !strings.Contains(body, "checksum") {
			t.Errorf("%s: %d %s, want 400 naming the checksum", name, code, body)
		}
	}
	if len(*asked) != 0 {
		t.Fatal("a mistyped address reached the node")
	}
}

// A query that starts 0x but is not 0x and 40 digits (a transaction hash as an
// EVM tool prints it) is not judged as an address.
func TestExplorerSearchDoesNotTake0xHashForAnAddress(t *testing.T) {
	a, _, _ := testAddr()
	answerCalls(t, a)
	code, _, body := get(Search, "/api/search?q=0x"+strings.Repeat("ab", 32))
	if code == 400 || strings.Contains(body, "Invalid address") {
		t.Fatalf("0x and a 64-digit hash: %d %s", code, body)
	}
}
